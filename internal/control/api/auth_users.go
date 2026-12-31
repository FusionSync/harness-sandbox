package api

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// -----------------------------------------------------------------------------
// 1. Auth (Standalone Setup + Login + Password)
// -----------------------------------------------------------------------------

func (s *Server) handleSetupStatus(c *gin.Context) {
	init, err := s.deps.Auth.IsInitialized(c.Request.Context())
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"initialized": init})
}

type setupRequest struct {
	Username    string `json:"username" validate:"required,min=2,max=64"`
	Password    string `json:"password" validate:"required,min=6,max=128"`
	DisplayName string `json:"displayName" validate:"max=128"`
}

func (s *Server) handleSetup(c *gin.Context) {
	var req setupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.validate.Struct(req); err != nil {
		writeErr(c, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	user, tok, exp, err := s.deps.Auth.Setup(c.Request.Context(), req.Username, req.Password, req.DisplayName)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"token":     tok,
		"expiresAt": exp,
		"user":      user,
	})
}

type loginRequest struct {
	Username string `json:"username" validate:"required"`
	Password string `json:"password" validate:"required"`
}

func (s *Server) handleLogin(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.validate.Struct(req); err != nil {
		writeErr(c, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	user, tok, exp, err := s.deps.Auth.Login(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"token":     tok,
		"expiresAt": exp,
		"user":      user,
	})
}

func (s *Server) handleAuthMe(c *gin.Context) {
	p := mustPrincipal(c)
	u, err := s.deps.Auth.GetUser(c.Request.Context(), p.UserID)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, u)
}

type changePasswordRequest struct {
	OldPassword string `json:"oldPassword" validate:"required"`
	NewPassword string `json:"newPassword" validate:"required,min=6,max=128"`
}

func (s *Server) handleChangePassword(c *gin.Context) {
	p := mustPrincipal(c)
	var req changePasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.validate.Struct(req); err != nil {
		writeErr(c, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	if err := s.deps.Auth.ChangePassword(c.Request.Context(), p.UserID, req.OldPassword, req.NewPassword); err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// -----------------------------------------------------------------------------
// 2. Users (Management & External Shadow Sync)
// -----------------------------------------------------------------------------

func (s *Server) handleListUsers(c *gin.Context) {
	users, err := s.deps.Auth.ListUsers(
		c.Request.Context(),
		c.Query("status"),
		c.Query("auth_provider"),
		c.Query("q"),
	)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"users": users})
}

type createUserRequest struct {
	Username     string         `json:"username" validate:"required,min=2,max=64"`
	Password     string         `json:"password" validate:"required,min=6,max=128"`
	DisplayName  string         `json:"displayName" validate:"max=128"`
	PlatformRole string         `json:"platformRole" validate:"omitempty,oneof=admin member"`
	Extra        map[string]any `json:"extra"`
}

func (s *Server) handleCreateUser(c *gin.Context) {
	p := mustPrincipal(c)
	var req createUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.validate.Struct(req); err != nil {
		writeErr(c, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	u, err := s.deps.Auth.CreateLocalUser(c.Request.Context(), &p.UserID, req.Username, req.Password, req.DisplayName, req.PlatformRole, req.Extra)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusCreated, u)
}

func (s *Server) handleGetUser(c *gin.Context) {
	p := mustPrincipal(c)
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	if !p.IsAdmin() && p.UserID != id {
		writeLocalizedErr(c, http.StatusForbidden, "forbidden", "err.user_cannot_view_other", nil, "cannot view another user")
		return
	}
	u, err := s.deps.Auth.GetUser(c.Request.Context(), id)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, u)
}

type updateUserRequest struct {
	DisplayName  *string        `json:"displayName"`
	PlatformRole *string        `json:"platformRole"`
	Status       *string        `json:"status"`
	Extra        map[string]any `json:"extra"`
}

func (s *Server) handleUpdateUser(c *gin.Context) {
	p := mustPrincipal(c)
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	if !p.IsAdmin() && p.UserID != id {
		writeLocalizedErr(c, http.StatusForbidden, "forbidden", "err.user_cannot_update_other", nil, "cannot update another user")
		return
	}
	var req updateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if !p.IsAdmin() && (req.PlatformRole != nil || req.Status != nil) {
		writeLocalizedErr(c, http.StatusForbidden, "forbidden", "err.user_role_status_admin_only", nil, "only admin can modify platformRole or status")
		return
	}
	u, err := s.deps.Auth.UpdateUser(c.Request.Context(), p.UserID, id, req.DisplayName, req.PlatformRole, req.Status, req.Extra)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, u)
}

type resetPasswordRequest struct {
	NewPassword string `json:"newPassword" validate:"required,min=6,max=128"`
}

func (s *Server) handleResetPassword(c *gin.Context) {
	p := mustPrincipal(c)
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	var req resetPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.validate.Struct(req); err != nil {
		writeErr(c, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	if err := s.deps.Auth.ResetPassword(c.Request.Context(), p.UserID, id, req.NewPassword); err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

type upsertExternalUserRequest struct {
	AuthProvider string         `json:"authProvider" validate:"required,min=1,max=32"`
	AuthSubject  string         `json:"authSubject" validate:"required,min=1,max=128"`
	Username     string         `json:"username" validate:"max=64"`
	DisplayName  string         `json:"displayName" validate:"max=128"`
	PlatformRole string         `json:"platformRole" validate:"omitempty,oneof=admin member"`
	Status       string         `json:"status" validate:"omitempty,oneof=active disabled"`
	Extra        map[string]any `json:"extra"`
}

func (s *Server) handleUpsertExternalUser(c *gin.Context) {
	p := mustPrincipal(c)
	var req upsertExternalUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.validate.Struct(req); err != nil {
		writeErr(c, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	u, err := s.deps.Auth.UpsertExternalUser(
		c.Request.Context(),
		&p.UserID,
		req.AuthProvider,
		req.AuthSubject,
		req.Username,
		req.DisplayName,
		req.PlatformRole,
		req.Status,
		req.Extra,
	)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, u)
}

// -----------------------------------------------------------------------------
// Pairing (/v1/pair/start & /v1/pair/exchange)
// -----------------------------------------------------------------------------

func (s *Server) handlePairStart(c *gin.Context) {
	p := mustPrincipal(c)
	var req struct {
		TTLSeconds int `json:"ttlSeconds"`
	}
	_ = c.ShouldBindJSON(&req)
	ttl := time.Duration(req.TTLSeconds) * time.Second
	pc, err := s.deps.Auth.StartPairing(c.Request.Context(), p.UserID, ttl)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, pc)
}

func (s *Server) handlePairExchange(c *gin.Context) {
	var req struct {
		Code       string `json:"code" validate:"required"`
		NodeID     string `json:"nodeId"`
		TTLSeconds int    `json:"ttlSeconds"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.validate.Struct(req); err != nil {
		writeErr(c, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	ttl := time.Duration(req.TTLSeconds) * time.Second
	tok, princ, err := s.deps.Auth.ExchangePairingCode(c.Request.Context(), req.Code, req.NodeID, ttl)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"token":     tok,
		"tenantId":  "default",
		"userId":    princ.UserID.String(),
		"subject":   princ.Subject,
		"expiresAt": princ.ExpiresAt,
	})
}
