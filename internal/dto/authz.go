package dto

import (
	"github.com/heliantheons/common/patch"
	"github.com/heliantheons/hermes/internal/models"
)

// ==================== Policy ====================

// PolicyCreateRequest 创建服务内预制 Scope 策略包请求。
type PolicyCreateRequest struct {
	PolicyID    string   `json:"policy_id" binding:"required"`
	Name        string   `json:"name" binding:"required"`
	Description *string  `json:"description,omitempty"`
	Scopes      []string `json:"scopes" binding:"required"`
}

// PolicyUpdateRequest 更新策略请求（JSON Merge Patch 语义）。
type PolicyUpdateRequest struct {
	Name        patch.Optional[string]   `json:"name,omitempty"`
	Description patch.Optional[string]   `json:"description,omitempty"`
	Scopes      patch.Optional[[]string] `json:"scopes,omitempty"`
}

// PolicyResponse 策略响应。
type PolicyResponse struct {
	PolicyID    string   `json:"policy_id"`
	ServiceID   string   `json:"service_id"`
	Name        string   `json:"name"`
	Description *string  `json:"description,omitempty"`
	Scopes      []string `json:"scopes"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
}

// NewPolicyResponse 构造策略响应。
func NewPolicyResponse(p *models.Policy) PolicyResponse {
	scopes := make([]string, len(p.Scopes))
	copy(scopes, p.Scopes)
	return PolicyResponse{
		PolicyID:    p.PolicyID,
		ServiceID:   p.ServiceID,
		Name:        p.Name,
		Description: p.Description,
		Scopes:      scopes,
		CreatedAt:   FormatTime(p.CreatedAt),
		UpdatedAt:   FormatTime(p.UpdatedAt),
	}
}

// PolicyReferencesResponse 策略引用面反查响应（删/改策略前评估影响面）。
type PolicyReferencesResponse struct {
	PolicyID string         `json:"policy_id"`
	Policies []string       `json:"policies"`
	Edges    []EdgeResponse `json:"edges"`
}

// ==================== Edge（图关系边） ====================

// EdgeCreateRequest 创建常驻关系边请求。
type EdgeCreateRequest struct {
	Entity    string  `json:"entity" binding:"required"`
	Relation  string  `json:"relation" binding:"required"`
	Target    string  `json:"target" binding:"required"`
	ExpiresAt *string `json:"expires_at,omitempty"`
}

// EdgeUpdateRequest 更新关系边请求（支持改 relation 或续期/取消 expires_at）。
type EdgeUpdateRequest struct {
	Relation  patch.Optional[string] `json:"relation,omitempty"`
	ExpiresAt patch.Optional[string] `json:"expires_at,omitempty"`
}

// EdgeResponse 关系边响应。
type EdgeResponse struct {
	EdgeID    uint    `json:"edge_id"`
	ServiceID string  `json:"service_id"`
	Entity    string  `json:"entity"`
	Relation  string  `json:"relation"`
	Target    string  `json:"target"`
	ExpiresAt *string `json:"expires_at,omitempty"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
}

// NewEdgeResponse 构造关系边响应。
func NewEdgeResponse(r *models.Relationship) EdgeResponse {
	resp := EdgeResponse{
		EdgeID:    r.ID,
		ServiceID: r.ServiceID,
		Entity:    r.Entity,
		Relation:  r.Relation,
		Target:    r.Target,
		CreatedAt: FormatTime(r.CreatedAt),
		UpdatedAt: FormatTime(r.UpdatedAt),
	}
	if r.ExpiresAt != nil {
		s := FormatTime(*r.ExpiresAt)
		resp.ExpiresAt = &s
	}
	return resp
}
