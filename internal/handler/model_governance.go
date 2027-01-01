package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Tencent/WeKnora/internal/config"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/modelgov"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// ModelGovernanceHandler exposes workspace policy and usage to administrators.
type ModelGovernanceHandler struct {
	service *modelgov.Service
	members interfaces.TenantMemberService
	cfg     *config.Config
}

// NewModelGovernanceHandler binds the ledger to workspace membership checks.
func NewModelGovernanceHandler(
	service *modelgov.Service, members interfaces.TenantMemberService, cfg *config.Config,
) *ModelGovernanceHandler {
	if service == nil {
		return nil
	}
	return &ModelGovernanceHandler{service, members, cfg}
}

// Require an actual admin even when legacy role enforcement is log-only.
// An API key must never be able to change its own budget.
func (h *ModelGovernanceHandler) governanceTenant(c *gin.Context) (uint64, bool) {
	ctx := c.Request.Context()
	caller := types.CallerFromContext(ctx)
	tenant, _ := types.TenantIDFromContext(ctx)
	_, key := types.TenantAPIKeyScopeFromContext(ctx)
	if key || tenant == 0 || caller.TenantID != tenant || !caller.Role.HasPermission(types.TenantRoleAdmin) {
		_ = c.Error(apperrors.NewForbiddenError("workspace administrator required"))
		return 0, false
	}
	if !middleware.IsCrossTenantSuperuser(ctx, h.cfg) {
		member, err := h.members.GetMembership(ctx, caller.UserID, tenant)
		if err != nil || member == nil || member.Status != types.TenantMemberStatusActive ||
			!member.Role.HasPermission(types.TenantRoleAdmin) {
			_ = c.Error(apperrors.NewForbiddenError("active workspace administrator required"))
			return 0, false
		}
	}
	return tenant, true
}

func governanceResult(c *gin.Context, data any, err error) {
	switch {
	case err == nil:
		c.JSON(http.StatusOK, gin.H{"success": true, "data": data})
	case errors.Is(err, modelgov.ErrConflict):
		_ = c.Error(apperrors.NewConflictError(err.Error()))
	case errors.Is(err, modelgov.ErrInvalid):
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
	default:
		logger.Errorf(c.Request.Context(), "model governance: %v", err)
		_ = c.Error(apperrors.NewInternalServerError("model governance unavailable"))
	}
}

// Policy reads the workspace policy when the governance module is enabled.
func (h *ModelGovernanceHandler) Policy(c *gin.Context) {
	tenant, ok := h.governanceTenant(c)
	if !ok {
		return
	}
	p, err := h.service.Policy(c.Request.Context(), tenant)
	governanceResult(c, p, err)
}

// Save updates the policy for the active workspace.
func (h *ModelGovernanceHandler) Save(c *gin.Context) {
	tenant, ok := h.governanceTenant(c)
	if !ok {
		return
	}
	var p modelgov.Policy
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 512<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || dec.Decode(&struct{}{}) != io.EOF {
		_ = c.Error(apperrors.NewBadRequestError("invalid model policy"))
		return
	}
	if p.TenantID != tenant {
		_ = c.Error(apperrors.NewForbiddenError("workspace changed"))
		return
	}
	saved, err := h.service.Save(c.Request.Context(), p)
	governanceResult(c, saved, err)
}

// Usage reports activity within the authorized workspace.
func (h *ModelGovernanceHandler) Usage(c *gin.Context) {
	tenant, ok := h.governanceTenant(c)
	if !ok {
		return
	}
	var f modelgov.Filter
	if c.ShouldBindQuery(&f) != nil {
		_ = c.Error(apperrors.NewBadRequestError("invalid filter"))
		return
	}
	report, err := h.service.Usage(c.Request.Context(), tenant, f)
	governanceResult(c, report, err)
}

// Platform reports aggregate activity to system administrators.
func (h *ModelGovernanceHandler) Platform(c *gin.Context) {
	ctx := c.Request.Context()
	if _, key := types.TenantAPIKeyScopeFromContext(ctx); key || !types.IsSystemAdminFromContext(ctx) {
		_ = c.Error(apperrors.NewForbiddenError("system administrator required"))
		return
	}
	report, err := h.service.Platform(ctx, modelgov.Filter{From: c.Query("from"), Until: c.Query("until")})
	governanceResult(c, report, err)
}
