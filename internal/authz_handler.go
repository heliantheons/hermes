package hermes

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/heliantheons/common/errs"
	"github.com/heliantheons/common/pagination"
	"github.com/heliantheons/hermes/internal/dto"
	"github.com/heliantheons/hermes/internal/models"
)

// ==================== Policy 管理接口 ====================

// ListPolicies GET /api/services/:service_id/policies
func (h *Handler) ListPolicies(c *gin.Context) {
	serviceID := c.Param("service_id")
	var req dto.ListRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	page, err := h.authz.ListPolicies(c.Request.Context(), serviceID, &req)
	if err != nil {
		writeAuthzHTTPError(c, err)
		return
	}
	c.JSON(http.StatusOK, pagination.Mapping(page, func(p *models.Policy) dto.PolicyResponse {
		return dto.NewPolicyResponse(p)
	}))
}

// GetPolicy GET /api/services/:service_id/policies/:policy_id
func (h *Handler) GetPolicy(c *gin.Context) {
	p, err := h.authz.GetPolicy(c.Request.Context(), c.Param("service_id"), c.Param("policy_id"))
	if err != nil {
		writeAuthzHTTPError(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.NewPolicyResponse(p))
}

// CreatePolicy POST /api/services/:service_id/policies
func (h *Handler) CreatePolicy(c *gin.Context) {
	var req dto.PolicyCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	p, err := h.authz.CreatePolicy(c.Request.Context(), c.Param("service_id"), &req)
	if err != nil {
		writeAuthzHTTPError(c, err)
		return
	}
	c.JSON(http.StatusCreated, dto.NewPolicyResponse(p))
}

// UpdatePolicy PATCH /api/services/:service_id/policies/:policy_id
func (h *Handler) UpdatePolicy(c *gin.Context) {
	var req dto.PolicyUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	p, err := h.authz.UpdatePolicy(c.Request.Context(), c.Param("service_id"), c.Param("policy_id"), &req)
	if err != nil {
		writeAuthzHTTPError(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.NewPolicyResponse(p))
}

// DeletePolicy DELETE /api/services/:service_id/policies/:policy_id
func (h *Handler) DeletePolicy(c *gin.Context) {
	if err := h.authz.DeletePolicy(c.Request.Context(), c.Param("service_id"), c.Param("policy_id")); err != nil {
		writeAuthzHTTPError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ListPolicyReferences GET /api/services/:service_id/policies/:policy_id/references
func (h *Handler) ListPolicyReferences(c *gin.Context) {
	serviceID := c.Param("service_id")
	policyID := c.Param("policy_id")

	policies, edges, err := h.authz.ListPolicyReferences(c.Request.Context(), serviceID, policyID)
	if err != nil {
		writeAuthzHTTPError(c, err)
		return
	}
	edgeResps := make([]dto.EdgeResponse, 0, len(edges))
	for i := range edges {
		edgeResps = append(edgeResps, dto.NewEdgeResponse(&edges[i]))
	}
	c.JSON(http.StatusOK, dto.PolicyReferencesResponse{
		PolicyID: policyID,
		Policies: policies,
		Edges:    edgeResps,
	})
}

// ==================== Edge（图边）管理接口 ====================

// ListEdges GET /api/services/:service_id/edges
func (h *Handler) ListEdges(c *gin.Context) {
	var req dto.ListRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	page, err := h.authz.ListEdges(c.Request.Context(), c.Param("service_id"), &req)
	if err != nil {
		writeAuthzHTTPError(c, err)
		return
	}
	c.JSON(http.StatusOK, pagination.Mapping(page, func(r *models.Relationship) dto.EdgeResponse {
		return dto.NewEdgeResponse(r)
	}))
}

// CreateEdge POST /api/services/:service_id/edges
func (h *Handler) CreateEdge(c *gin.Context) {
	var req dto.EdgeCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	rel, err := h.authz.CreateEdge(c.Request.Context(), c.Param("service_id"), &req)
	if err != nil {
		writeAuthzHTTPError(c, err)
		return
	}
	c.JSON(http.StatusCreated, dto.NewEdgeResponse(rel))
}

// UpdateEdge PATCH /api/services/:service_id/edges/:edge_id
func (h *Handler) UpdateEdge(c *gin.Context) {
	edgeID, err := strconv.ParseUint(c.Param("edge_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid edge_id"})
		return
	}
	var req dto.EdgeUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	rel, err := h.authz.UpdateEdge(c.Request.Context(), c.Param("service_id"), uint(edgeID), &req)
	if err != nil {
		writeAuthzHTTPError(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.NewEdgeResponse(rel))
}

// DeleteEdge DELETE /api/services/:service_id/edges/:edge_id
func (h *Handler) DeleteEdge(c *gin.Context) {
	edgeID, err := strconv.ParseUint(c.Param("edge_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid edge_id"})
		return
	}
	if err := h.authz.DeleteEdgeByID(c.Request.Context(), c.Param("service_id"), uint(edgeID)); err != nil {
		writeAuthzHTTPError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func writeAuthzHTTPError(c *gin.Context, err error) {
	switch {
	case errs.IsKind(err, errs.KindInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errs.IsKind(err, errs.KindNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errs.IsKind(err, errs.KindConflict):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	}
}
