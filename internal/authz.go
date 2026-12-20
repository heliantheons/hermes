package hermes

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/heliantheons/common/errs"
	"github.com/heliantheons/common/filter"
	"github.com/heliantheons/common/pagination"
	"github.com/heliantheons/common/patch"
	"github.com/heliantheons/hermes/internal/dto"
	"github.com/heliantheons/hermes/internal/models"
)

// AuthzEventPublisher 权限变更事件发布接口（预留给 Keryx 事件流，供 Aegis 与独立审计服务订阅）。
type AuthzEventPublisher interface {
	PublishAuthzChanged(ctx context.Context, change models.AuthzChange)
}

type noopAuthzPublisher struct{}

func (noopAuthzPublisher) PublishAuthzChanged(context.Context, models.AuthzChange) {}

// AuthzService 负责按 service_id 隔离的 Policy 与图边管理、写入校验及快照同步读取。
type AuthzService struct {
	db        *gorm.DB
	publisher AuthzEventPublisher
}

// SetPublisher 配置权限变更事件发布器（传入 nil 时退回空实现）。
func (s *AuthzService) SetPublisher(pub AuthzEventPublisher) {
	if pub == nil {
		s.publisher = noopAuthzPublisher{}
		return
	}
	s.publisher = pub
}

// ==================== Policy 管理 ====================

// CreatePolicy 在指定服务下创建策略包（校验 scope 合法性、@ 引用存在性与无环）。
func (s *AuthzService) CreatePolicy(ctx context.Context, serviceID string, req *dto.PolicyCreateRequest) (*models.Policy, error) {
	if err := validatePolicyFields(serviceID, req.PolicyID, req.Name, req.Scopes); err != nil {
		return nil, err
	}

	var created models.Policy
	var change models.AuthzChange
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := validatePolicyGraph(tx, serviceID, req.PolicyID, req.Scopes); err != nil {
			return err
		}
		created = models.Policy{
			ServiceID:   serviceID,
			PolicyID:    req.PolicyID,
			Name:        strings.TrimSpace(req.Name),
			Description: req.Description,
			Scopes:      models.StringArray(req.Scopes),
		}
		if err := tx.Create(&created).Error; err != nil {
			return fmt.Errorf("创建策略失败: %w", err)
		}
		ch, err := recordAuthzChange(tx, serviceID, models.AuthzKindPolicy, models.AuthzOpUpsert, true, created.PolicyID)
		if err != nil {
			return err
		}
		change = ch
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.publish(ctx, change)
	return &created, nil
}

// GetPolicy 获取单条策略定义。
func (s *AuthzService) GetPolicy(ctx context.Context, serviceID, policyID string) (*models.Policy, error) {
	var p models.Policy
	if err := s.db.WithContext(ctx).
		Where("service_id = ? AND policy_id = ?", serviceID, policyID).
		First(&p).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errs.NotFound("策略不存在")
		}
		return nil, fmt.Errorf("获取策略失败: %w", err)
	}
	return &p, nil
}

var policyFilters = filter.Whitelist{
	"policy_id": {filter.Eq, filter.Pre},
	"name":      {filter.Eq, filter.Pre},
}

// ListPolicies 按游标分页列出服务内策略。
func (s *AuthzService) ListPolicies(ctx context.Context, serviceID string, req *dto.ListRequest) (*pagination.Items[models.Policy], error) {
	query := s.db.WithContext(ctx).Model(&models.Policy{}).Where("service_id = ?", serviceID)
	query = filter.Apply(query, req.Filter, policyFilters)
	return pagination.CursorPaginate[models.Policy](query, req.Pagination)
}

// UpdatePolicy 更新策略（JSON Merge Patch 语义；修改 scopes 时校验 @ 引用存在性与无环）。
func (s *AuthzService) UpdatePolicy(ctx context.Context, serviceID, policyID string, req *dto.PolicyUpdateRequest) (*models.Policy, error) {
	var updated models.Policy
	var change models.AuthzChange
	changed := false

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := loadPolicyForUpdate(tx, serviceID, policyID, &updated); err != nil {
			return err
		}
		updates, err := buildPolicyUpdates(tx, serviceID, policyID, req)
		if err != nil || len(updates) == 0 {
			return err
		}

		updates["updated_at"] = time.Now().UTC()
		if err := tx.Model(&updated).Updates(updates).Error; err != nil {
			return fmt.Errorf("更新策略失败: %w", err)
		}
		if err := tx.First(&updated, updated.ID).Error; err != nil {
			return fmt.Errorf("获取更新后策略失败: %w", err)
		}
		ch, err := recordAuthzChange(tx, serviceID, models.AuthzKindPolicy, models.AuthzOpUpsert, true, policyID)
		if err != nil {
			return err
		}
		change = ch
		changed = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	if changed {
		s.publish(ctx, change)
	}
	return &updated, nil
}

// ListPolicyReferences 反查引用了 @<policy_id> 的其他策略与关系边（用于删除前检查与影响面评估）。
func (s *AuthzService) ListPolicyReferences(ctx context.Context, serviceID, policyID string) ([]string, []models.Relationship, error) {
	refToken := "@" + policyID

	var refPolicies []models.Policy
	if err := s.db.WithContext(ctx).
		Where("service_id = ? AND scopes @> ARRAY[?]::text[]", serviceID, refToken).
		Find(&refPolicies).Error; err != nil {
		return nil, nil, fmt.Errorf("反查策略引用失败: %w", err)
	}
	policyIDs := make([]string, 0, len(refPolicies))
	for _, p := range refPolicies {
		policyIDs = append(policyIDs, p.PolicyID)
	}

	var refEdges []models.Relationship
	if err := s.db.WithContext(ctx).
		Where("service_id = ? AND relation = ?", serviceID, refToken).
		Order("_id ASC").
		Find(&refEdges).Error; err != nil {
		return nil, nil, fmt.Errorf("反查关系边引用失败: %w", err)
	}
	return policyIDs, refEdges, nil
}

// DeletePolicy 删除策略（若仍被其他策略或关系边引用则拒绝删除，防止断链）。
func (s *AuthzService) DeletePolicy(ctx context.Context, serviceID, policyID string) error {
	var change models.AuthzChange
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		refToken := "@" + policyID
		var policyCount int64
		if err := tx.Model(&models.Policy{}).
			Where("service_id = ? AND scopes @> ARRAY[?]::text[]", serviceID, refToken).
			Count(&policyCount).Error; err != nil {
			return fmt.Errorf("检查策略引用失败: %w", err)
		}
		if policyCount > 0 {
			return errs.Newf(errs.KindConflict, "策略 %s 仍被 %d 条策略引用，无法删除", policyID, policyCount)
		}

		var edgeCount int64
		if err := tx.Model(&models.Relationship{}).
			Where("service_id = ? AND relation = ?", serviceID, refToken).
			Count(&edgeCount).Error; err != nil {
			return fmt.Errorf("检查关系边引用失败: %w", err)
		}
		if edgeCount > 0 {
			return errs.Newf(errs.KindConflict, "策略 %s 仍被 %d 条关系边引用，无法删除", policyID, edgeCount)
		}

		res := tx.Where("service_id = ? AND policy_id = ?", serviceID, policyID).Delete(&models.Policy{})
		if res.Error != nil {
			return fmt.Errorf("删除策略失败: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return errs.NotFound("策略不存在")
		}
		ch, err := recordAuthzChange(tx, serviceID, models.AuthzKindPolicy, models.AuthzOpDelete, true, policyID)
		if err != nil {
			return err
		}
		change = ch
		return nil
	})
	if err != nil {
		return err
	}
	s.publish(ctx, change)
	return nil
}

// ==================== Edge（图边）管理 ====================

var edgeFilters = filter.Whitelist{
	"entity":   {filter.Eq},
	"relation": {filter.Eq},
	"target":   {filter.Eq},
}

// ListEdges 列出服务内关系边（支持 entity 正向、target 反向、relation 按角色/策略反查 + 游标分页）。
func (s *AuthzService) ListEdges(ctx context.Context, serviceID string, req *dto.ListRequest) (*pagination.Items[models.Relationship], error) {
	query := s.db.WithContext(ctx).Model(&models.Relationship{}).Where("service_id = ?", serviceID)
	query = filter.Apply(query, req.Filter, edgeFilters)
	return pagination.CursorPaginate[models.Relationship](query, req.Pagination)
}

// CreateEdge 在指定服务下创建常驻关系边（@<policy_id> 边会校验策略存在性）。
func (s *AuthzService) CreateEdge(ctx context.Context, serviceID string, req *dto.EdgeCreateRequest) (*models.Relationship, error) {
	if err := validateEdgeFields(serviceID, req.Entity, req.Relation, req.Target); err != nil {
		return nil, err
	}
	var expiresAt *time.Time
	if req.ExpiresAt != nil {
		exp, err := time.Parse(time.RFC3339, *req.ExpiresAt)
		if err != nil {
			return nil, errs.Invalidf("解析过期时间失败: %v", err)
		}
		expiresAt = &exp
	}

	var rel models.Relationship
	var change models.AuthzChange
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := ensurePolicyExistsForRelation(tx, serviceID, req.Relation); err != nil {
			return err
		}
		rel = models.Relationship{
			ServiceID: serviceID,
			Entity:    req.Entity,
			Relation:  req.Relation,
			Target:    req.Target,
			ExpiresAt: expiresAt,
		}
		if err := tx.Create(&rel).Error; err != nil {
			return fmt.Errorf("创建关系边失败: %w", err)
		}
		ch, err := recordAuthzChange(tx, serviceID, models.AuthzKindRelationship, models.AuthzOpUpsert, isSkeletonEntity(rel.Entity), rel.Entity)
		if err != nil {
			return err
		}
		change = ch
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.publish(ctx, change)
	return &rel, nil
}

// UpdateEdge 更新服务内关系边（支持改 relation 或续期/清除 expires_at）。
func (s *AuthzService) UpdateEdge(ctx context.Context, serviceID string, edgeID uint, req *dto.EdgeUpdateRequest) (*models.Relationship, error) {
	var rel models.Relationship
	var change models.AuthzChange
	changed := false

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := loadEdgeForUpdate(tx, serviceID, edgeID, &rel); err != nil {
			return err
		}
		updates, err := buildEdgeUpdates(tx, serviceID, req)
		if err != nil || len(updates) == 0 {
			return err
		}

		updates["updated_at"] = time.Now().UTC()
		if err := tx.Model(&rel).Updates(updates).Error; err != nil {
			return fmt.Errorf("更新关系边失败: %w", err)
		}
		if err := tx.First(&rel, rel.ID).Error; err != nil {
			return fmt.Errorf("获取更新后关系边失败: %w", err)
		}
		ch, err := recordAuthzChange(tx, serviceID, models.AuthzKindRelationship, models.AuthzOpUpsert, isSkeletonEntity(rel.Entity), rel.Entity)
		if err != nil {
			return err
		}
		change = ch
		changed = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	if changed {
		s.publish(ctx, change)
	}
	return &rel, nil
}

// DeleteEdgeByID 按主键删除服务内关系边。
func (s *AuthzService) DeleteEdgeByID(ctx context.Context, serviceID string, edgeID uint) error {
	var change models.AuthzChange
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rel models.Relationship
		if err := tx.Where("_id = ? AND service_id = ?", edgeID, serviceID).First(&rel).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errs.NotFound("关系边不存在")
			}
			return fmt.Errorf("查询关系边失败: %w", err)
		}
		if err := tx.Delete(&rel).Error; err != nil {
			return fmt.Errorf("删除关系边失败: %w", err)
		}
		ch, err := recordAuthzChange(tx, serviceID, models.AuthzKindRelationship, models.AuthzOpDelete, isSkeletonEntity(rel.Entity), rel.Entity)
		if err != nil {
			return err
		}
		change = ch
		return nil
	})
	if err != nil {
		return err
	}
	s.publish(ctx, change)
	return nil
}

// ==================== Aegis 快照预热与增量追平查询 ====================

// AuthzSnapshot 单个服务的预热数据包（供后续 gRPC AuthzService 暴露给 Aegis）。
type AuthzSnapshot struct {
	Seq           uint64
	Policies      []models.Policy
	SkeletonEdges []models.Relationship
	UserEdges     []models.Relationship
}

// LoadServiceSnapshot 读取单服务的最新水位、策略与骨架边；
// 当 prewarmUserLimit > 0 且未过期 user:* 边数不超过阈值时一并返回供启动预热。
func (s *AuthzService) LoadServiceSnapshot(ctx context.Context, serviceID string, prewarmUserLimit int64) (*AuthzSnapshot, error) {
	now := time.Now().UTC()
	var snap AuthzSnapshot

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var maxSeq uint64
		if err := tx.Model(&models.AuthzChange{}).
			Where("service_id = ?", serviceID).
			Select("COALESCE(MAX(seq), 0)").
			Scan(&maxSeq).Error; err != nil {
			return fmt.Errorf("查询权限同步水位失败: %w", err)
		}
		snap.Seq = maxSeq

		if err := tx.Where("service_id = ?", serviceID).Order("_id ASC").Find(&snap.Policies).Error; err != nil {
			return fmt.Errorf("预热策略失败: %w", err)
		}

		// 命中部分索引 idx_relationship_skeleton (WHERE NOT starts_with(entity, 'user:'))
		if err := tx.Where("service_id = ? AND NOT starts_with(entity, 'user:') AND (expires_at IS NULL OR expires_at > ?)", serviceID, now).
			Order("_id ASC").
			Find(&snap.SkeletonEdges).Error; err != nil {
			return fmt.Errorf("预热骨架边失败: %w", err)
		}

		if prewarmUserLimit > 0 {
			var userCount int64
			if err := tx.Model(&models.Relationship{}).
				Where("service_id = ? AND starts_with(entity, 'user:') AND (expires_at IS NULL OR expires_at > ?)", serviceID, now).
				Count(&userCount).Error; err != nil {
				return fmt.Errorf("统计用户入口边失败: %w", err)
			}
			if userCount > 0 && userCount <= prewarmUserLimit {
				if err := tx.Where("service_id = ? AND starts_with(entity, 'user:') AND (expires_at IS NULL OR expires_at > ?)", serviceID, now).
					Order("_id ASC").
					Find(&snap.UserEdges).Error; err != nil {
					return fmt.Errorf("预热用户入口边失败: %w", err)
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &snap, nil
}

// LoadUserEdges 按唯一覆盖索引单点读取指定用户的有效出边。
func (s *AuthzService) LoadUserEdges(ctx context.Context, serviceID, entity string) ([]models.Relationship, error) {
	var rels []models.Relationship
	if err := s.db.WithContext(ctx).
		Where("service_id = ? AND entity = ? AND (expires_at IS NULL OR expires_at > ?)", serviceID, entity, time.Now().UTC()).
		Find(&rels).Error; err != nil {
		return nil, fmt.Errorf("查询用户入口边失败: %w", err)
	}
	return rels, nil
}

// ListChanges 读取指定服务 seq > afterSeq 的增量同步流水；若 afterSeq 已被清理则返回 needReload=true。
func (s *AuthzService) ListChanges(ctx context.Context, serviceID string, afterSeq uint64, limit int) ([]models.AuthzChange, bool, error) {
	if limit <= 0 {
		limit = 1000
	}
	var minSeq uint64
	if err := s.db.WithContext(ctx).Model(&models.AuthzChange{}).
		Where("service_id = ?", serviceID).
		Select("COALESCE(MIN(seq), 0)").
		Scan(&minSeq).Error; err != nil {
		return nil, false, fmt.Errorf("检查同步水位边界失败: %w", err)
	}
	if minSeq > 0 && afterSeq > 0 && afterSeq+1 < minSeq {
		return nil, true, nil
	}

	var changes []models.AuthzChange
	if err := s.db.WithContext(ctx).
		Where("service_id = ? AND seq > ?", serviceID, afterSeq).
		Order("seq ASC").
		Limit(limit).
		Find(&changes).Error; err != nil {
		return nil, false, fmt.Errorf("拉取权限增量流水失败: %w", err)
	}
	return changes, false, nil
}

// ==================== 内部辅助与校验 ====================

func (s *AuthzService) publish(ctx context.Context, change models.AuthzChange) {
	if s.publisher == nil {
		return
	}
	s.publisher.PublishAuthzChanged(ctx, change)
}

func recordAuthzChange(tx *gorm.DB, serviceID string, kind, op int16, isSkeleton bool, entityKey string) (models.AuthzChange, error) {
	ch := models.AuthzChange{
		ServiceID:  serviceID,
		Kind:       kind,
		Op:         op,
		IsSkeleton: isSkeleton,
		EntityKey:  entityKey,
	}
	if err := tx.Create(&ch).Error; err != nil {
		return models.AuthzChange{}, fmt.Errorf("写入权限同步水位失败: %w", err)
	}
	return ch, nil
}

func ensurePolicyExistsForRelation(tx *gorm.DB, serviceID, relation string) error {
	if !strings.HasPrefix(relation, "@") {
		return nil
	}
	policyID := relation[1:]
	var count int64
	if err := tx.Model(&models.Policy{}).
		Where("service_id = ? AND policy_id = ?", serviceID, policyID).
		Count(&count).Error; err != nil {
		return fmt.Errorf("校验策略存在性失败: %w", err)
	}
	if count == 0 {
		return errs.Newf(errs.KindNotFound, "引用的策略 %s 不存在", relation)
	}
	return nil
}

func validatePolicyGraph(tx *gorm.DB, serviceID, targetPolicyID string, targetScopes []string) error {
	var existing []models.Policy
	if err := tx.Where("service_id = ?", serviceID).Find(&existing).Error; err != nil {
		return fmt.Errorf("加载服务策略失败: %w", err)
	}

	adj := make(map[string][]string, len(existing)+1)
	for _, p := range existing {
		adj[p.PolicyID] = extractPolicyRefs(p.Scopes)
	}
	adj[targetPolicyID] = extractPolicyRefs(targetScopes)

	for _, ref := range adj[targetPolicyID] {
		if _, ok := adj[ref]; !ok {
			return errs.Invalidf("引用的策略 @%s 不存在", ref)
		}
	}
	return detectPolicyCycle(adj)
}

func extractPolicyRefs(scopes []string) []string {
	var refs []string
	for _, s := range scopes {
		if strings.HasPrefix(s, "@") {
			refs = append(refs, s[1:])
		}
	}
	return refs
}

// detectPolicyCycle 对服务内所有策略的 @ 引用图执行三色 DFS 环检测。
func detectPolicyCycle(adj map[string][]string) error {
	// 0=未访问, 1=访问中, 2=已完成
	state := make(map[string]uint8, len(adj))
	var dfs func(u string) error
	dfs = func(u string) error {
		state[u] = 1
		for _, v := range adj[u] {
			switch state[v] {
			case 1:
				return errs.Invalidf("检测到策略循环引用: @%s -> @%s", u, v)
			case 0:
				if err := dfs(v); err != nil {
					return err
				}
			}
		}
		state[u] = 2
		return nil
	}
	for id := range adj {
		if state[id] == 0 {
			if err := dfs(id); err != nil {
				return err
			}
		}
	}
	return nil
}

func validatePolicyFields(serviceID, policyID, name string, scopes []string) error {
	if serviceID == "" || hasAuthzWhitespace(serviceID) {
		return errs.Invalid("service_id 非法")
	}
	if !isValidPolicyID(policyID) {
		return errs.Invalidf("policy_id %q 非法（不能包含 @、/ 或空白）", policyID)
	}
	if strings.TrimSpace(name) == "" {
		return errs.Invalid("策略名称不能为空")
	}
	return validatePolicyScopes(scopes)
}

func validatePolicyScopes(scopes []string) error {
	for _, s := range scopes {
		if strings.HasPrefix(s, "@") {
			if !isValidPolicyID(s[1:]) {
				return errs.Invalidf("非法策略引用 %q", s)
			}
			continue
		}
		if !isValidScopePath(s) {
			return errs.Invalidf("非法 scope 路径 %q", s)
		}
	}
	return nil
}

func validateEdgeFields(serviceID, entity, relation, target string) error {
	if serviceID == "" || hasAuthzWhitespace(serviceID) {
		return errs.Invalid("service_id 非法")
	}
	if !isValidEntityKey(entity) {
		return errs.Invalidf("entity %q 必须为 type:id 格式", entity)
	}
	if !isValidEntityKey(target) {
		return errs.Invalidf("target %q 必须为 type:id 格式", target)
	}
	if entity == target {
		return errs.Invalid("entity 与 target 不能相同（禁止自环）")
	}
	return validateRelationName(relation)
}

func validateRelationName(rel string) error {
	if rel == "" || hasAuthzWhitespace(rel) {
		return errs.Invalid("relation 不能为空或包含空白")
	}
	if strings.HasPrefix(rel, "@") && !isValidPolicyID(rel[1:]) {
		return errs.Invalidf("非法策略边 %q", rel)
	}
	return nil
}

func isValidPolicyID(id string) bool {
	return id != "" && !hasAuthzWhitespace(id) && !strings.ContainsAny(id, "@/")
}

func isValidEntityKey(s string) bool {
	if s == "" || hasAuthzWhitespace(s) {
		return false
	}
	idx := strings.IndexByte(s, ':')
	return idx > 0 && idx < len(s)-1
}

func isValidScopePath(s string) bool {
	if s == "" || hasAuthzWhitespace(s) {
		return false
	}
	if s == "*" {
		return true
	}
	return s[0] != '/' && s[len(s)-1] != '/' && !strings.Contains(s, "//")
}

func hasAuthzWhitespace(s string) bool {
	return strings.ContainsAny(s, " \t\n\r\f\v")
}

func isSkeletonEntity(entity string) bool {
	return !strings.HasPrefix(entity, "user:")
}

func loadPolicyForUpdate(tx *gorm.DB, serviceID, policyID string, dst *models.Policy) error {
	if err := tx.Where("service_id = ? AND policy_id = ?", serviceID, policyID).First(dst).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errs.NotFound("策略不存在")
		}
		return fmt.Errorf("查询策略失败: %w", err)
	}
	return nil
}

func buildPolicyUpdates(tx *gorm.DB, serviceID, policyID string, req *dto.PolicyUpdateRequest) (map[string]any, error) {
	updates := patch.Collect(
		patch.Field("name", req.Name),
		patch.Field("description", req.Description),
	)
	if req.Name.IsPresent() && !req.Name.IsNull() && strings.TrimSpace(req.Name.Value()) == "" {
		return nil, errs.Invalid("策略名称不能为空")
	}
	if !req.Scopes.IsPresent() {
		return updates, nil
	}
	if req.Scopes.IsNull() {
		return nil, errs.Invalid("scopes 不能为 null")
	}
	scopes := req.Scopes.Value()
	if err := validatePolicyScopes(scopes); err != nil {
		return nil, err
	}
	if err := validatePolicyGraph(tx, serviceID, policyID, scopes); err != nil {
		return nil, err
	}
	updates["scopes"] = models.StringArray(scopes)
	return updates, nil
}

func loadEdgeForUpdate(tx *gorm.DB, serviceID string, edgeID uint, dst *models.Relationship) error {
	if err := tx.Where("_id = ? AND service_id = ?", edgeID, serviceID).First(dst).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errs.NotFound("关系边不存在")
		}
		return fmt.Errorf("查询关系边失败: %w", err)
	}
	return nil
}

func buildEdgeUpdates(tx *gorm.DB, serviceID string, req *dto.EdgeUpdateRequest) (map[string]any, error) {
	updates := make(map[string]any, 3)
	if req.Relation.IsPresent() {
		if req.Relation.IsNull() {
			return nil, errs.Invalid("relation 不能为空")
		}
		newRel := req.Relation.Value()
		if err := validateRelationName(newRel); err != nil {
			return nil, err
		}
		if err := ensurePolicyExistsForRelation(tx, serviceID, newRel); err != nil {
			return nil, err
		}
		updates["relation"] = newRel
	}
	if !req.ExpiresAt.IsPresent() {
		return updates, nil
	}
	if req.ExpiresAt.IsNull() {
		updates["expires_at"] = nil
		return updates, nil
	}
	exp, err := time.Parse(time.RFC3339, req.ExpiresAt.Value())
	if err != nil {
		return nil, errs.Invalidf("解析过期时间失败: %v", err)
	}
	updates["expires_at"] = exp
	return updates, nil
}
