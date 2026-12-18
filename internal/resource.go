package hermes

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/heliantheons/common/filter"
	"github.com/heliantheons/common/logger"
	"github.com/heliantheons/common/pagination"
	"github.com/heliantheons/common/patch"
	"github.com/heliantheons/hermes/internal/dto"
	"github.com/heliantheons/hermes/internal/models"
)

// ==================== ApplicationServiceRelation 相关 ====================

// SetApplicationServiceRelations 设置应用可访问的服务和关系
func (s *ResourceService) SetApplicationServiceRelations(ctx context.Context, req *dto.ApplicationServiceRelationRequest) error {
	if err := s.db.WithContext(ctx).Where("app_id = ? AND service_id = ?", req.AppID, req.ServiceID).
		Delete(&models.ApplicationServiceRelation{}).Error; err != nil {
		return fmt.Errorf("删除旧关系失败: %w", err)
	}

	for _, relation := range req.Relations {
		rel := &models.ApplicationServiceRelation{
			AppID:     req.AppID,
			ServiceID: req.ServiceID,
			Relation:  relation,
		}
		if err := s.db.WithContext(ctx).Create(rel).Error; err != nil {
			logger.Errorf("创建应用服务关系失败: %v", err)
		}
	}
	return nil
}

// ListApplicationServiceRelations 获取应用可访问的服务和关系
func (s *ResourceService) ListApplicationServiceRelations(ctx context.Context, appID string) ([]models.ApplicationServiceRelation, error) {
	var relations []models.ApplicationServiceRelation
	if err := s.db.WithContext(ctx).Where("app_id = ?", appID).Find(&relations).Error; err != nil {
		return nil, fmt.Errorf("获取应用服务关系失败: %w", err)
	}
	return relations, nil
}

// GetServiceApplicationRelations 获取服务已授权给哪些应用及授予的权限
func (s *ResourceService) GetServiceApplicationRelations(ctx context.Context, serviceID string) ([]models.ApplicationServiceRelation, error) {
	var relations []models.ApplicationServiceRelation
	if err := s.db.WithContext(ctx).Where("service_id = ?", serviceID).Find(&relations).Error; err != nil {
		return nil, fmt.Errorf("获取服务已授权应用失败: %w", err)
	}
	return relations, nil
}

// GetServiceAppRelations 获取某服务授予某应用的关系列表
func (s *ResourceService) GetServiceAppRelations(ctx context.Context, serviceID, appID string) ([]string, error) {
	var relations []models.ApplicationServiceRelation
	if err := s.db.WithContext(ctx).Where("service_id = ? AND app_id = ?", serviceID, appID).Find(&relations).Error; err != nil {
		return nil, fmt.Errorf("获取服务应用关系失败: %w", err)
	}
	rels := make([]string, 0, len(relations))
	for i := range relations {
		rels = append(rels, relations[i].Relation)
	}
	return rels, nil
}

// ==================== Relationship 相关 ====================

// CreateRelationship 创建关系
func (s *ResourceService) CreateRelationship(ctx context.Context, req *dto.RelationshipCreateRequest) (*models.Relationship, error) {
	var expiresAt *time.Time
	if req.ExpiresAt != nil {
		exp, err := time.Parse(time.RFC3339, *req.ExpiresAt)
		if err != nil {
			return nil, fmt.Errorf("解析过期时间失败: %w", err)
		}
		expiresAt = &exp
	}

	rel := &models.Relationship{
		ServiceID: req.ServiceID,
		Entity:    models.FormatEntity(req.SubjectType, req.SubjectID),
		Relation:  req.Relation,
		Target:    models.FormatEntity(req.ObjectType, req.ObjectID),
		ExpiresAt: expiresAt,
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(rel).Error; err != nil {
			return fmt.Errorf("创建关系失败: %w", err)
		}
		_, err := recordAuthzChange(tx, rel.ServiceID, models.AuthzKindRelationship, models.AuthzOpUpsert, isSkeletonEntity(rel.Entity), rel.Entity)
		return err
	})
	if err != nil {
		return nil, err
	}
	return rel, nil
}

// DeleteRelationship 删除关系
func (s *ResourceService) DeleteRelationship(ctx context.Context, req *dto.RelationshipDeleteRequest) error {
	entity := models.FormatEntity(req.SubjectType, req.SubjectID)
	target := models.FormatEntity(req.ObjectType, req.ObjectID)
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where(
			"service_id = ? AND entity = ? AND relation = ? AND target = ?",
			req.ServiceID, entity, req.Relation, target,
		).Delete(&models.Relationship{})
		if res.Error != nil {
			return fmt.Errorf("删除关系失败: %w", res.Error)
		}
		if res.RowsAffected > 0 {
			_, err := recordAuthzChange(tx, req.ServiceID, models.AuthzKindRelationship, models.AuthzOpDelete, isSkeletonEntity(entity), entity)
			return err
		}
		return nil
	})
}

var relationshipFilters = filter.Whitelist{
	"service_id": {filter.Eq},
	"entity":     {filter.Eq},
	"relation":   {filter.Eq},
	"target":     {filter.Eq},
}

// ListRelationships 列出关系（游标分页）
func (s *ResourceService) ListRelationships(ctx context.Context, req *dto.ListRequest) (*pagination.Items[models.Relationship], error) {
	query := s.db.WithContext(ctx).Model(&models.Relationship{})
	query = filter.Apply(query, req.Filter, relationshipFilters)
	return pagination.CursorPaginate[models.Relationship](query, req.Pagination)
}

// ListRelationshipsBySubject 按精确条件查询关系（不分页），供内部服务调用
func (s *ResourceService) ListRelationshipsBySubject(ctx context.Context, serviceID, subjectType, subjectID string) ([]models.Relationship, error) {
	var rels []models.Relationship
	entity := models.FormatEntity(subjectType, subjectID)
	query := s.db.WithContext(ctx).Where("service_id = ? AND entity = ?", serviceID, entity)
	if err := query.Find(&rels).Error; err != nil {
		return nil, fmt.Errorf("查询关系失败: %w", err)
	}
	return rels, nil
}

// UpdateRelationship 更新关系（JSON Merge Patch 语义）
func (s *ResourceService) UpdateRelationship(ctx context.Context, req *dto.RelationshipUpdateRequest) (*models.Relationship, error) {
	entity := models.FormatEntity(req.SubjectType, req.SubjectID)
	target := models.FormatEntity(req.ObjectType, req.ObjectID)
	var rel models.Relationship
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where(
			"service_id = ? AND entity = ? AND relation = ? AND target = ?",
			req.ServiceID, entity, req.Relation, target,
		).First(&rel).Error; err != nil {
			return fmt.Errorf("关系不存在: %w", err)
		}

		updates := patch.Collect(
			patch.Field("relation", req.NewRelation),
		)

		if req.ExpiresAt.IsPresent() {
			if req.ExpiresAt.IsNull() {
				updates["expires_at"] = nil
			} else {
				exp, err := time.Parse(time.RFC3339, req.ExpiresAt.Value())
				if err != nil {
					return fmt.Errorf("解析过期时间失败: %w", err)
				}
				updates["expires_at"] = exp
			}
		}

		if len(updates) == 0 {
			return nil
		}
		updates["updated_at"] = time.Now().UTC()

		if err := tx.Model(&rel).Updates(updates).Error; err != nil {
			return fmt.Errorf("更新关系失败: %w", err)
		}
		if err := tx.First(&rel, rel.ID).Error; err != nil {
			return fmt.Errorf("获取更新后的关系失败: %w", err)
		}
		_, err := recordAuthzChange(tx, rel.ServiceID, models.AuthzKindRelationship, models.AuthzOpUpsert, isSkeletonEntity(rel.Entity), rel.Entity)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &rel, nil
}

// ==================== App Service Relationship 相关（RESTful 风格）====================

var appServiceRelationshipFilters = filter.Whitelist{
	"entity":   {filter.Eq},
	"relation": {filter.Eq},
	"target":   {filter.Eq},
}

// verifyAppServiceAccess 验证应用是否有权访问该服务
func (s *ResourceService) verifyAppServiceAccess(ctx context.Context, appID, serviceID string) error {
	var app models.Application
	if err := s.db.WithContext(ctx).Where("app_id = ?", appID).First(&app).Error; err != nil {
		return fmt.Errorf("应用不存在: %w", err)
	}
	var svc models.Service
	if err := s.db.WithContext(ctx).Where("service_id = ?", serviceID).First(&svc).Error; err != nil {
		return fmt.Errorf("服务不存在: %w", err)
	}
	var relation models.ApplicationServiceRelation
	if err := s.db.WithContext(ctx).Where("app_id = ? AND service_id = ?", appID, serviceID).First(&relation).Error; err != nil {
		return fmt.Errorf("应用无权访问该服务")
	}
	return nil
}

// ListAppServiceRelationships 列出应用服务下的关系（游标分页）
func (s *ResourceService) ListAppServiceRelationships(ctx context.Context, appID, serviceID string, req *dto.ListRequest) (*pagination.Items[models.Relationship], error) {
	if err := s.verifyAppServiceAccess(ctx, appID, serviceID); err != nil {
		return nil, err
	}
	query := s.db.WithContext(ctx).Model(&models.Relationship{}).Where("service_id = ?", serviceID)
	query = filter.Apply(query, req.Filter, appServiceRelationshipFilters)
	return pagination.CursorPaginate[models.Relationship](query, req.Pagination)
}

// CreateAppServiceRelationship 在应用服务下创建关系
func (s *ResourceService) CreateAppServiceRelationship(ctx context.Context, appID, serviceID string, req *dto.AppServiceRelationshipCreateRequest) (*models.Relationship, error) {
	if err := s.verifyAppServiceAccess(ctx, appID, serviceID); err != nil {
		return nil, err
	}

	var expiresAt *time.Time
	if req.ExpiresAt != nil {
		exp, err := time.Parse(time.RFC3339, *req.ExpiresAt)
		if err != nil {
			return nil, fmt.Errorf("解析过期时间失败: %w", err)
		}
		expiresAt = &exp
	}

	rel := &models.Relationship{
		ServiceID: serviceID,
		Entity:    models.FormatEntity(req.SubjectType, req.SubjectID),
		Relation:  req.Relation,
		Target:    models.FormatEntity(req.ObjectType, req.ObjectID),
		ExpiresAt: expiresAt,
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(rel).Error; err != nil {
			return fmt.Errorf("创建关系失败: %w", err)
		}
		_, err := recordAuthzChange(tx, rel.ServiceID, models.AuthzKindRelationship, models.AuthzOpUpsert, isSkeletonEntity(rel.Entity), rel.Entity)
		return err
	})
	if err != nil {
		return nil, err
	}
	return rel, nil
}

// UpdateAppServiceRelationship 在应用服务下更新关系（JSON Merge Patch 语义）
func (s *ResourceService) UpdateAppServiceRelationship(ctx context.Context, appID, serviceID string, relationshipID uint, req *dto.AppServiceRelationshipUpdateRequest) (*models.Relationship, error) {
	if err := s.verifyAppServiceAccess(ctx, appID, serviceID); err != nil {
		return nil, err
	}

	var rel models.Relationship
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("_id = ? AND service_id = ?", relationshipID, serviceID).First(&rel).Error; err != nil {
			return fmt.Errorf("关系不存在: %w", err)
		}

		updates := patch.Collect(
			patch.Field("relation", req.NewRelation),
		)

		if req.ExpiresAt.IsPresent() {
			if req.ExpiresAt.IsNull() {
				updates["expires_at"] = nil
			} else {
				exp, err := time.Parse(time.RFC3339, req.ExpiresAt.Value())
				if err != nil {
					return fmt.Errorf("解析过期时间失败: %w", err)
				}
				updates["expires_at"] = exp
			}
		}

		if len(updates) == 0 {
			return nil
		}
		updates["updated_at"] = time.Now().UTC()

		if err := tx.Model(&rel).Updates(updates).Error; err != nil {
			return fmt.Errorf("更新关系失败: %w", err)
		}
		if err := tx.First(&rel, rel.ID).Error; err != nil {
			return fmt.Errorf("获取更新后的关系失败: %w", err)
		}
		_, err := recordAuthzChange(tx, rel.ServiceID, models.AuthzKindRelationship, models.AuthzOpUpsert, isSkeletonEntity(rel.Entity), rel.Entity)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &rel, nil
}

// DeleteAppServiceRelationship 在应用服务下删除关系
func (s *ResourceService) DeleteAppServiceRelationship(ctx context.Context, appID, serviceID string, relationshipID uint) error {
	if err := s.verifyAppServiceAccess(ctx, appID, serviceID); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rel models.Relationship
		if err := tx.Where("_id = ? AND service_id = ?", relationshipID, serviceID).First(&rel).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return fmt.Errorf("查询关系失败: %w", err)
		}
		if err := tx.Delete(&rel).Error; err != nil {
			return fmt.Errorf("删除关系失败: %w", err)
		}
		_, err := recordAuthzChange(tx, serviceID, models.AuthzKindRelationship, models.AuthzOpDelete, isSkeletonEntity(rel.Entity), rel.Entity)
		return err
	})
}
