package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/grant"
	"github.com/harness-sandbox/harness-sandbox/internal/control/scheduler"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

func (s *HTTPServer) handleSupervisors(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
		return
	}
	if s.pool == nil {
		writeJSON(w, http.StatusOK, map[string]any{"supervisors": []scheduler.SupervisorNode{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"supervisors": s.pool.List("")})
}

func (s *HTTPServer) handleSupervisorSubroute(w http.ResponseWriter, r *http.Request) {
	if s.pool == nil {
		writeError(w, http.StatusServiceUnavailable, "no_pool", "supervisor pool not configured")
		return
	}
	p, _ := auth.FromContext(r.Context())
	if !p.HasRole(auth.RoleService) && !p.HasRole(auth.RoleAdmin) {
		writeError(w, http.StatusForbidden, "forbidden", "service or admin role required")
		return
	}

	action := strings.TrimPrefix(r.URL.Path, "/v1/supervisors/")
	switch action {
	case "register":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		var req struct {
			Pod     string                `json:"pod"`
			BaseURL string                `json:"baseUrl"`
			Backend scheduler.BackendKind `json:"backend"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Pod == "" || req.BaseURL == "" {
			writeError(w, http.StatusBadRequest, "bad_request", "pod and baseUrl are required")
			return
		}
		s.pool.Register(ids.PodName(req.Pod), req.BaseURL, req.Backend)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})

	case "heartbeat":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		var req struct {
			Pod      string                `json:"pod"`
			BaseURL  string                `json:"baseUrl"`
			Capacity supervisorv1.Capacity `json:"capacity"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Pod == "" {
			writeError(w, http.StatusBadRequest, "bad_request", "pod is required")
			return
		}
		s.pool.Heartbeat(ids.PodName(req.Pod), req.BaseURL, req.Capacity)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})

	default:
		writeError(w, http.StatusNotFound, "not_found", "unknown supervisor route")
	}
}

func (s *HTTPServer) handleGrants(w http.ResponseWriter, r *http.Request) {
	if s.deps.Grants == nil {
		writeError(w, http.StatusServiceUnavailable, "no_grants", "grant service not configured")
		return
	}
	p, _ := auth.FromContext(r.Context())

	switch r.Method {
	case http.MethodGet:
		list, err := s.deps.Grants.List(r.Context(), p)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"grants": list})

	case http.MethodPost:
		var req struct {
			NodeID          string     `json:"nodeId"`
			GranteeTenantID string     `json:"granteeTenantId"`
			GranteeUserID   string     `json:"granteeUserId"`
			Role            grant.Role `json:"role"`
			Scopes          []string   `json:"scopes"`
			ExpiresAt       time.Time  `json:"expiresAt"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
			return
		}
		granteeTenant := ids.TenantID(req.GranteeTenantID)
		if granteeTenant == "" {
			granteeTenant = p.TenantID
		}
		created, err := s.deps.Grants.Create(r.Context(), p, grant.Grant{
			Resource:  ids.NodeKey{Owner: p.Owner(), NodeID: ids.NodeID(req.NodeID)},
			Grantee:   ids.Owner{TenantID: granteeTenant, UserID: ids.UserID(req.GranteeUserID)},
			Role:      req.Role,
			Scopes:    req.Scopes,
			ExpiresAt: req.ExpiresAt,
		})
		if err != nil {
			mapDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, created)

	default:
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET or POST required")
	}
}

func (s *HTTPServer) handleGrantSubroute(w http.ResponseWriter, r *http.Request) {
	if s.deps.Grants == nil {
		writeError(w, http.StatusServiceUnavailable, "no_grants", "grant service not configured")
		return
	}
	p, _ := auth.FromContext(r.Context())
	rest := strings.TrimPrefix(r.URL.Path, "/v1/grants/")

	if rest == "ticket" {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		var req struct {
			OwnerTenantID string `json:"ownerTenantId"`
			OwnerUserID   string `json:"ownerUserId"`
			NodeID        string `json:"nodeId"`
			SessionID     string `json:"sessionId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
			return
		}
		ownerTenant := ids.TenantID(req.OwnerTenantID)
		if ownerTenant == "" {
			ownerTenant = p.TenantID
		}
		ownerUser := ids.UserID(req.OwnerUserID)
		if ownerUser == "" {
			ownerUser = p.UserID
		}
		tok, claims, err := s.deps.Grants.IssueTicket(r.Context(), p, ids.NodeKey{
			Owner:  ids.Owner{TenantID: ownerTenant, UserID: ownerUser},
			NodeID: ids.NodeID(req.NodeID),
		}, req.SessionID)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ticket": tok, "claims": claims})
		return
	}

	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "DELETE required")
		return
	}
	if err := s.deps.Grants.Revoke(r.Context(), p, rest); err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
