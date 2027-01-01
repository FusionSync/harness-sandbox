package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/console"
	ctli18n "github.com/harness-sandbox/harness-sandbox/internal/control/i18n"
	"github.com/harness-sandbox/harness-sandbox/internal/control/ice"
	"github.com/harness-sandbox/harness-sandbox/internal/control/instance"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/policy"
	"github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/controlv1"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/meshv1"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

const ctxPrincipalKey = "harness.principal"

// ReadinessChecker verifies backing infrastructure (DB + optional Redis).
type ReadinessChecker func(ctx context.Context) error

// Deps bundles all domain services required by the Gin HTTP server.
type Deps struct {
	Auth            *auth.Service
	Mesh            *mesh.Service
	ICE             *ice.Service
	Policy          *policy.Engine
	Signal          *signal.Hub
	Instances       *instance.Service
	Hosts           *instance.HostRegistry
	I18n            *ctli18n.Catalog
	SupervisorToken string
	CompatPrefixes  []string
	Readiness       ReadinessChecker
}

// Server is the Gin-powered harness-control v2 HTTP API server.
type Server struct {
	deps     Deps
	engine   *gin.Engine
	validate *validator.Validate
	proxy    *dataPlaneProxy
}

// NewServer builds the Gin engine and mounts all 7 clean business route groups.
func NewServer(deps Deps) *Server {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	if deps.I18n != nil {
		r.Use(deps.I18n.Middleware())
	} else {
		r.Use(ctli18n.Middleware())
	}

	s := &Server{
		deps:     deps,
		engine:   r,
		validate: validator.New(),
	}
	s.proxy = newDataPlaneProxy(s)
	if deps.Instances != nil {
		deps.Instances.SetOnCloseProxy(func(id uuid.UUID) {
			s.proxy.CloseAll(id.String())
		})
	}

	s.registerRoutes()
	return s
}

// Handler returns the http.Handler interface of the Gin engine.
func (s *Server) Handler() http.Handler { return s.engine }

// Engine returns the underlying *gin.Engine (used for route introspection / OpenAPI alignment).
func (s *Server) Engine() *gin.Engine { return s.engine }

// CloseProxyConnections immediately severs all live proxy streams and WS for an instance.
func (s *Server) CloseProxyConnections(instanceID uuid.UUID) int {
	return s.proxy.CloseAll(instanceID.String())
}

func (s *Server) registerRoutes() {
	// Health endpoints (unauthenticated).
	s.engine.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	s.engine.GET("/readyz", func(c *gin.Context) {
		if s.deps.Readiness != nil {
			if err := s.deps.Readiness(c.Request.Context()); err != nil {
				writeErr(c, http.StatusServiceUnavailable, "not_ready", err.Error())
				return
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready"})
	})

	// Embedded web console (/ -> /console/, /console, /console/*filepath SPA).
	console.Mount(s.engine)

	// Signaling WebSocket (authenticates via channel JWT).
	if s.deps.Signal != nil {
		s.engine.GET("/v1/signal/ws", func(c *gin.Context) {
			s.deps.Signal.ServeHTTP(c.Writer, c.Request)
		})
	}

	v1 := s.engine.Group("/v1")

	// 1. Auth (public setup/login + authenticated me/password)
	v1.GET("/auth/setup-status", s.handleSetupStatus)
	v1.POST("/auth/setup", s.handleSetup)
	v1.POST("/auth/login", s.handleLogin)

	// Pairing exchange is unauthenticated (redeems one-time code).
	v1.POST("/pair/exchange", s.handlePairExchange)

	// Authenticated /v1 group
	authed := v1.Group("", s.authMiddleware())
	{
		// 1. Auth (authenticated)
		authed.GET("/auth/me", s.handleAuthMe)
		authed.PUT("/auth/password", s.handleChangePassword)

		// 2. Users
		authed.GET("/users", s.requireAdmin(), s.handleListUsers)
		authed.POST("/users", s.requireAdmin(), s.handleCreateUser)
		authed.GET("/users/:id", s.handleGetUser)
		authed.PATCH("/users/:id", s.handleUpdateUser)
		authed.POST("/users/:id/reset-password", s.requireAdmin(), s.handleResetPassword)
		authed.PUT("/users/external", s.requireAdmin(), s.handleUpsertExternalUser)

		// 3. Nodes & Pairing
		authed.POST("/pair/start", s.handlePairStart)
		authed.GET("/nodes", s.handleListNodes)
		authed.GET("/nodes/:id", s.handleGetNode)
		authed.PATCH("/nodes/:id", s.handleUpdateNode)
		authed.POST("/nodes/:id/archive", s.handleArchiveNode)

		// 4. Relays
		authed.GET("/relays", s.handleListRelays)
		authed.POST("/relays", s.requireAdmin(), s.handleCreateRelay)
		authed.PATCH("/relays/:id", s.requireAdmin(), s.handleUpdateRelay)
		authed.DELETE("/relays/:id", s.requireAdmin(), s.handleDeleteRelay)

		// 5. Connections (real partitioned audit)
		authed.GET("/connections", s.handleListConnections)
		authed.POST("/connections/report", s.handleReportConnection)

		// 6. Instances & Fixed-Container Hosts
		authed.GET("/instances", s.handleListInstances)
		authed.POST("/instances", s.handleCreateInstance)
		authed.GET("/instances/:id", s.handleGetInstance)
		authed.DELETE("/instances/:id", s.handleDeleteInstance)
		authed.POST("/instances/:id/start", s.handleStartInstance)
		authed.POST("/instances/:id/suspend", s.handleSuspendInstance)
		authed.POST("/instances/:id/stop", s.handleStopInstance)
		authed.Any("/instances/:id/proxy/*path", s.handleInstanceProxy)

		authed.GET("/hosts", s.handleListHosts)
		authed.POST("/hosts/register", s.requireAdmin(), s.handleRegisterHost)
		authed.POST("/hosts/heartbeat", s.requireAdmin(), s.handleHeartbeatHost)

		// 7. Extensible Policy Center
		authed.GET("/policies", s.handleListPolicies)
		authed.POST("/policies", s.handleUpsertPolicy)
		authed.PATCH("/policies/:id", s.handleUpdatePolicy)
		authed.DELETE("/policies/:id", s.handleDeletePolicy)
		authed.GET("/policy/capabilities", s.handleListCapabilities)
		authed.POST("/policy/capabilities", s.requireAdmin(), s.handleRegisterCapabilities)
		authed.POST("/policy/ticket", s.handleIssuePolicyTicket)
	}

	// DeviceNet client wire protocol mounted at /v1/mesh + optional compat prefixes (e.g. /client).
	s.mountMeshRoutes(s.engine.Group(meshv1.PrefixV1, s.authMiddleware()))
	seen := map[string]bool{meshv1.PrefixV1: true}
	for _, prefix := range s.deps.CompatPrefixes {
		p := "/" + strings.Trim(strings.TrimSpace(prefix), "/")
		if p == "/" || seen[p] {
			continue
		}
		seen[p] = true
		s.mountMeshRoutes(s.engine.Group(p, s.authMiddleware()))
	}
}

func (s *Server) mountMeshRoutes(g *gin.RouterGroup) {
	g.POST(meshv1.PathChallenge, s.handleMeshChallenge)
	g.POST(meshv1.PathRegister, s.handleMeshRegister)
	g.POST(meshv1.PathEndpoints, s.handleMeshEndpoints)
	g.POST(meshv1.PathReady, s.handleMeshReady)
	g.POST(meshv1.PathToken, s.handleMeshToken)
	g.POST(meshv1.PathICEServers, s.handleMeshICEServers)
	g.POST(meshv1.PathSignal, s.handleMeshSignal)
	g.POST(meshv1.PathClose, s.handleMeshClose)
	g.POST(meshv1.PathDevices, s.handleMeshDevices)
	g.GET(meshv1.PathDevices, s.handleMeshDevices)
	g.POST(meshv1.PathAuditReport, s.handleMeshAuditReport)
}

func (s *Server) authMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		tok := extractBearerToken(c.Request)
		if tok == "" {
			writeLocalizedErr(c, http.StatusUnauthorized, "unauthenticated", "err.missing_bearer_token", nil, "missing bearer token")
			c.Abort()
			return
		}
		p, err := s.deps.Auth.Authenticate(c.Request.Context(), tok)
		if err != nil {
			if errors.Is(err, auth.ErrUserDisabled) {
				writeLocalizedErr(c, http.StatusForbidden, "user_disabled", "err.user_disabled", nil, err.Error())
			} else {
				writeLocalizedErr(c, http.StatusUnauthorized, "unauthenticated", "err.invalid_token", nil, "invalid or expired token")
			}
			c.Abort()
			return
		}
		c.Set(ctxPrincipalKey, p)
		c.Next()
	}
}

func (s *Server) requireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		p := mustPrincipal(c)
		if !p.IsAdmin() {
			writeLocalizedErr(c, http.StatusForbidden, "forbidden", "err.admin_required", nil, "admin role required")
			c.Abort()
			return
		}
		c.Next()
	}
}

func mustPrincipal(c *gin.Context) auth.Principal {
	v, ok := c.Get(ctxPrincipalKey)
	if !ok {
		return auth.Principal{}
	}
	p, _ := v.(auth.Principal)
	return p
}

func extractBearerToken(r *http.Request) string {
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authz) > 7 && strings.EqualFold(authz[:7], "Bearer ") {
		return strings.TrimSpace(authz[7:])
	}
	if alt := strings.TrimSpace(r.Header.Get("access-token")); alt != "" {
		return alt
	}
	return ""
}

func writeLocalizedErr(c *gin.Context, status int, code, msgID string, data map[string]any, fallback string) {
	loc := ctli18n.FromContext(c)
	c.JSON(status, controlv1.Error{
		Code:    code,
		Message: loc.T(msgID, data, fallback),
	})
}

func writeErr(c *gin.Context, status int, code, msg string) {
	loc := ctli18n.FromContext(c)
	switch {
	case msg == "invalid json":
		msg = loc.T("err.invalid_json", nil, msg)
	case code == "validation_error":
		msg = loc.T("err.validation_error", map[string]any{"Detail": msg}, msg)
	case code == "signal_rejected":
		msg = loc.T("err.signal_rejected", map[string]any{"Reason": msg}, msg)
	case code == "not_ready":
		msg = loc.T("err.not_ready", nil, msg)
	case code == "bad_request" && loc.HasMessage("err.bad_request") && msg == "":
		msg = loc.T("err.bad_request", nil, msg)
	}
	c.JSON(status, controlv1.Error{Code: code, Message: msg})
}

func parseUUIDParam(c *gin.Context, name string) (uuid.UUID, bool) {
	raw := strings.TrimSpace(c.Param(name))
	id, err := uuid.Parse(raw)
	if err != nil {
		writeLocalizedErr(c, http.StatusBadRequest, "bad_request", "err.invalid_uuid", map[string]any{"Param": name}, "invalid UUID parameter: "+name)
		return uuid.Nil, false
	}
	return id, true
}

func mapDomainErr(c *gin.Context, err error) {
	var supErr *supervisorv1.APIError
	if errors.As(err, &supErr) {
		writeErr(c, supErr.StatusCode, string(supErr.Err.Code), supErr.Err.Message)
		return
	}
	switch {
	case errors.Is(err, auth.ErrInvalidCredential):
		writeLocalizedErr(c, http.StatusUnauthorized, "unauthenticated", "err.invalid_credential", nil, err.Error())
	case errors.Is(err, auth.ErrInvalidPairing):
		writeLocalizedErr(c, http.StatusUnauthorized, "unauthenticated", "err.invalid_pairing", nil, err.Error())
	case errors.Is(err, auth.ErrUnauthenticated):
		writeLocalizedErr(c, http.StatusUnauthorized, "unauthenticated", "err.unauthenticated", nil, err.Error())
	case errors.Is(err, auth.ErrUserDisabled):
		writeLocalizedErr(c, http.StatusForbidden, "user_disabled", "err.user_disabled", nil, err.Error())
	case errors.Is(err, auth.ErrAlreadySetup):
		writeLocalizedErr(c, http.StatusConflict, "already_initialized", "err.already_initialized", nil, err.Error())
	case errors.Is(err, auth.ErrExternalPassword):
		writeLocalizedErr(c, http.StatusBadRequest, "bad_request", "err.external_password", nil, err.Error())
	case errors.Is(err, mesh.ErrDeviceNetIDMismatch):
		writeLocalizedErr(c, http.StatusBadRequest, "bad_request", "err.device_net_id_mismatch", nil, err.Error())
	case errors.Is(err, policy.ErrDomainRequired):
		writeLocalizedErr(c, http.StatusBadRequest, "validation_error", "err.policy_domain_required", nil, err.Error())
	case errors.Is(err, policy.ErrInvalidRule):
		if detail := strings.TrimSpace(strings.TrimPrefix(err.Error(), policy.ErrInvalidRule.Error()+":")); detail != "" && detail != err.Error() {
			writeLocalizedErr(c, http.StatusBadRequest, "bad_request", "err.policy_invalid_rule_detail", map[string]any{"Detail": detail}, err.Error())
		} else {
			writeLocalizedErr(c, http.StatusBadRequest, "bad_request", "err.policy_invalid_rule", nil, err.Error())
		}
	case errors.Is(err, instance.ErrUnsupportedProvider):
		writeLocalizedErr(c, http.StatusBadRequest, "bad_request", "err.unsupported_provider", nil, err.Error())
	case errors.Is(err, mesh.ErrInvalidInput):
		writeLocalizedErr(c, http.StatusBadRequest, "bad_request", "err.bad_request", nil, err.Error())
	case errors.Is(err, mesh.ErrBadProof):
		writeLocalizedErr(c, http.StatusUnauthorized, "bad_proof", "err.bad_proof", nil, err.Error())
	case errors.Is(err, mesh.ErrNodeArchived):
		writeLocalizedErr(c, http.StatusForbidden, "node_archived", "err.node_archived", nil, err.Error())
	case errors.Is(err, policy.ErrSourcePriorityError):
		writeLocalizedErr(c, http.StatusForbidden, "forbidden", "err.policy_source_priority", nil, err.Error())
	case errors.Is(err, mesh.ErrForbidden):
		// Preserve dynamic policy deny reason (e.g. extra.reason) in localized message.
		if reason := strings.TrimSpace(strings.TrimPrefix(err.Error(), mesh.ErrForbidden.Error()+":")); reason != "" && reason != err.Error() {
			writeLocalizedErr(c, http.StatusForbidden, "forbidden", "err.forbidden_reason", map[string]any{"Reason": reason}, err.Error())
		} else {
			writeLocalizedErr(c, http.StatusForbidden, "forbidden", "err.forbidden", nil, err.Error())
		}
	case errors.Is(err, auth.ErrForbidden), errors.Is(err, instance.ErrForbidden):
		writeLocalizedErr(c, http.StatusForbidden, "forbidden", "err.forbidden", nil, err.Error())
	case errors.Is(err, auth.ErrUserNotFound):
		writeLocalizedErr(c, http.StatusNotFound, "not_found", "err.user_not_found", nil, err.Error())
	case errors.Is(err, mesh.ErrNodeNotFound):
		writeLocalizedErr(c, http.StatusNotFound, "not_found", "err.node_not_found", nil, err.Error())
	case errors.Is(err, ice.ErrRelayNotFound):
		writeLocalizedErr(c, http.StatusNotFound, "not_found", "err.relay_not_found", nil, err.Error())
	case errors.Is(err, instance.ErrNotFound):
		writeLocalizedErr(c, http.StatusNotFound, "not_found", "err.instance_not_found", nil, err.Error())
	case errors.Is(err, policy.ErrRuleNotFound):
		writeLocalizedErr(c, http.StatusNotFound, "not_found", "err.policy_not_found", nil, err.Error())
	case errors.Is(err, policy.ErrRuleConflict):
		writeLocalizedErr(c, http.StatusConflict, "conflict", "err.policy_conflict", nil, err.Error())
	case errors.Is(err, mesh.ErrStaleBoot):
		writeLocalizedErr(c, http.StatusConflict, "conflict", "err.stale_boot", nil, err.Error())
	case errors.Is(err, instance.ErrConflict):
		writeLocalizedErr(c, http.StatusConflict, "conflict", "err.instance_conflict", nil, err.Error())
	case errors.Is(err, auth.ErrConflict):
		writeLocalizedErr(c, http.StatusConflict, "conflict", "err.conflict", nil, err.Error())
	case errors.Is(err, instance.ErrNoCapacity):
		writeLocalizedErr(c, http.StatusServiceUnavailable, "no_capacity", "err.no_capacity", nil, err.Error())
	case errors.Is(err, instance.ErrProviderNotImplemented):
		writeLocalizedErr(c, http.StatusNotImplemented, "not_implemented", "err.not_implemented", nil, err.Error())
	default:
		// Detect unique / check constraint errors cleanly as 409/400.
		msg := err.Error()
		if strings.Contains(strings.ToLower(msg), "unique") || strings.Contains(strings.ToLower(msg), "duplicate key") {
			writeLocalizedErr(c, http.StatusConflict, "conflict", "err.conflict", nil, msg)
			return
		}
		if strings.Contains(strings.ToLower(msg), "check constraint") {
			writeLocalizedErr(c, http.StatusBadRequest, "constraint_violation", "err.constraint_violation", nil, msg)
			return
		}
		writeLocalizedErr(c, http.StatusInternalServerError, "internal", "err.internal", nil, msg)
	}
}

func callerMaxPolicySource(p auth.Principal) string {
	if p.IsAdmin() {
		return store.PolicySourceAdmin
	}
	return store.PolicySourceOwner
}
