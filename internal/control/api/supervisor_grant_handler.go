package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/grant"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/scheduler"
	"github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/controlv1"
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

type createGrantRequest struct {
	// Legacy direct-grant fields (preserved 100% backward-compatible).
	OwnerTenantID   string     `json:"ownerTenantId,omitempty"`
	OwnerUserID     string     `json:"ownerUserId,omitempty"`
	NodeID          string     `json:"nodeId,omitempty"`
	GranteeTenantID string     `json:"granteeTenantId,omitempty"`
	GranteeUserID   string     `json:"granteeUserId,omitempty"`
	Role            grant.Role `json:"role,omitempty"`
	Scopes          []string   `json:"scopes,omitempty"`
	ExpiresAt       time.Time  `json:"expiresAt,omitempty"`

	// Stage 5 unified PolicyBinding fields.
	Subject      *grant.SubjectRef       `json:"subject,omitempty"`
	Selector     *grant.ResourceSelector `json:"selector,omitempty"`
	ExternalID   string                  `json:"externalId,omitempty"`
	Labels       map[string]string       `json:"labels,omitempty"`
	Preset       grant.Preset            `json:"preset,omitempty"`
	Capabilities []string                `json:"capabilities,omitempty"`
	Protocols    []string                `json:"protocols,omitempty"`
	Effect       grant.Effect            `json:"effect,omitempty"`
	Source       grant.PolicySource      `json:"source,omitempty"`
	ExternalRef  string                  `json:"externalRef,omitempty"`
	Revision     int64                   `json:"revision,omitempty"`
}

func (req createGrantRequest) toDomainGrant(p auth.Principal) grant.Grant {
	owner := p.Owner()
	if p.HasRole(auth.RoleAdmin) || p.HasRole(auth.RoleService) {
		if req.OwnerTenantID != "" {
			owner.TenantID = ids.TenantID(req.OwnerTenantID)
		}
		if req.OwnerUserID != "" {
			owner.UserID = ids.UserID(req.OwnerUserID)
		}
	}
	granteeTenant := ids.TenantID(req.GranteeTenantID)
	if granteeTenant == "" {
		granteeTenant = p.TenantID
	}

	g := grant.Grant{
		Resource:     ids.NodeKey{Owner: owner, NodeID: ids.NodeID(req.NodeID)},
		Grantee:      ids.Owner{TenantID: granteeTenant, UserID: ids.UserID(req.GranteeUserID)},
		Subject:      req.Subject,
		Selector:     req.Selector,
		Preset:       req.Preset,
		Role:         req.Role,
		Capabilities: req.Capabilities,
		Protocols:    req.Protocols,
		Scopes:       req.Scopes,
		Effect:       req.Effect,
		Source:       req.Source,
		ExternalRef:  req.ExternalRef,
		Revision:     req.Revision,
		CreatedBy:    p.Owner(),
		ExpiresAt:    req.ExpiresAt,
	}
	if g.Selector == nil && (req.ExternalID != "" || len(req.Labels) > 0) {
		g.Selector = &grant.ResourceSelector{
			ExternalID: ids.ExternalID(req.ExternalID),
			Labels:     req.Labels,
		}
		if req.NodeID != "" {
			g.Selector.NodeKey = g.Resource
		}
	}
	return g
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
		var req createGrantRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
			return
		}
		created, err := s.deps.Grants.Create(r.Context(), p, req.toDomainGrant(p))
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

	// L2 idempotent binding upsert/delete by externalRef: /v1/grants/by-ref/{externalRef}
	if strings.HasPrefix(rest, "by-ref/") {
		extRef := strings.TrimPrefix(rest, "by-ref/")
		if extRef == "" {
			writeError(w, http.StatusBadRequest, "bad_request", "externalRef is required")
			return
		}
		switch r.Method {
		case http.MethodPut:
			var req createGrantRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
				return
			}
			req.ExternalRef = extRef
			if req.Source == "" {
				req.Source = grant.SourcePush
			}
			saved, err := s.deps.Grants.Create(r.Context(), p, req.toDomainGrant(p))
			if err != nil {
				mapDomainError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, saved)
		case http.MethodDelete:
			gs, ok := s.deps.Grants.(*grant.DefaultService)
			if !ok {
				writeError(w, http.StatusNotImplemented, "not_supported", "delete by ref unsupported")
				return
			}
			if err := gs.DeleteByExternalRef(r.Context(), p, extRef); err != nil {
				mapDomainError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		default:
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "PUT or DELETE required")
		}
		return
	}

	if rest == "ticket" {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		var req struct {
			OwnerTenantID string `json:"ownerTenantId"`
			OwnerUserID   string `json:"ownerUserId"`
			NodeID        string `json:"nodeId"`
			ExternalID    string `json:"externalId"`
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
		nodeKey := ids.NodeKey{
			Owner:  ids.Owner{TenantID: ownerTenant, UserID: ownerUser},
			NodeID: ids.NodeID(req.NodeID),
		}
		res := grant.ResourceDesc{
			NodeKey:    nodeKey,
			ExternalID: ids.ExternalID(req.ExternalID),
		}
		if s.deps.Mesh != nil {
			if req.ExternalID != "" && req.NodeID == "" {
				if n, err := s.deps.Mesh.GetByExternalID(r.Context(), p, ids.ExternalID(req.ExternalID)); err == nil {
					res = meshNodeToResourceDesc(n)
				}
			} else if n, err := s.deps.Mesh.Get(r.Context(), nodeKey); err == nil {
				res = meshNodeToResourceDesc(n)
			}
		}

		var (
			tok    string
			claims grant.TicketClaims
			err    error
		)
		if gs, ok := s.deps.Grants.(*grant.DefaultService); ok {
			tok, claims, err = gs.IssueTicketForResource(r.Context(), p, res, req.SessionID)
		} else {
			tok, claims, err = s.deps.Grants.IssueTicket(r.Context(), p, res.NodeKey, req.SessionID)
		}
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

// POST /v1/principals/{userId}/revoke — Sub-2s Kill Switch:
// advances revoked_before[tenant:user], optionally denylists jti, and immediately
// kicks all live signaling WebSockets and data-plane proxy streams for that user.
func (s *HTTPServer) handlePrincipalSubroute(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	rest := strings.TrimPrefix(r.URL.Path, "/v1/principals/")
	userID, action, _ := strings.Cut(rest, "/")
	if userID == "" || action != "revoke" {
		writeError(w, http.StatusNotFound, "not_found", "unknown principal route")
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	isPrivileged := p.HasRole(auth.RoleAdmin) || p.HasRole(auth.RoleService)
	if !isPrivileged && string(p.UserID) != userID {
		writeError(w, http.StatusForbidden, "forbidden", "admin, service, or self required to revoke principal")
		return
	}

	var req controlv1.PrincipalRevokeRequest
	_ = json.NewDecoder(r.Body).Decode(&req)

	tenant := p.TenantID
	if isPrivileged && strings.TrimSpace(req.TenantID) != "" {
		tenant = ids.TenantID(strings.TrimSpace(req.TenantID))
	}
	targetOwner := ids.Owner{TenantID: tenant, UserID: ids.UserID(userID)}

	var revokedBefore time.Time
	if gs, ok := s.deps.Grants.(*grant.DefaultService); ok {
		revokedBefore = gs.RevokePrincipal(targetOwner)
		if strings.TrimSpace(req.JTI) != "" {
			ttl := time.Duration(req.JTITTLSeconds) * time.Second
			gs.RevokeJTI(strings.TrimSpace(req.JTI), ttl)
		}
	} else {
		revokedBefore = time.Now().UTC()
	}

	disconnectedSignals := 0
	if wsHub, ok := s.deps.Hub.(*signal.EmbeddedWSHub); ok {
		disconnectedSignals = wsHub.DisconnectOwner(targetOwner, 1008)
	}
	closedProxies := s.proxy.CloseByOwner(targetOwner)

	writeJSON(w, http.StatusOK, controlv1.PrincipalRevokeResponse{
		OK:                  true,
		TenantID:            string(targetOwner.TenantID),
		UserID:              string(targetOwner.UserID),
		RevokedBefore:       revokedBefore,
		DisconnectedSignals: disconnectedSignals,
		ClosedProxies:       closedProxies,
	})
}

// POST /v1/policy/simulate — real-time permission simulator.
func (s *HTTPServer) handlePolicySimulate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	gs, ok := s.deps.Grants.(*grant.DefaultService)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "no_grants", "grant service not configured")
		return
	}
	caller, _ := auth.FromContext(r.Context())
	var req controlv1.PolicySimulateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}

	simPrincipal := caller
	if req.Principal != nil {
		isPrivileged := caller.HasRole(auth.RoleAdmin) || caller.HasRole(auth.RoleService)
		reqUser := ids.UserID(strings.TrimSpace(req.Principal.UserID))
		reqTenant := ids.TenantID(strings.TrimSpace(req.Principal.TenantID))
		if reqTenant == "" {
			reqTenant = caller.TenantID
		}
		if reqUser == "" {
			reqUser = caller.UserID
		}
		if !isPrivileged && (reqTenant != caller.TenantID || reqUser != caller.UserID) {
			writeError(w, http.StatusForbidden, "forbidden", "admin or service role required to simulate other principals")
			return
		}
		simPrincipal = auth.Principal{
			TenantID: reqTenant,
			UserID:   reqUser,
			Subject:  string(reqUser),
			Roles:    req.Principal.Roles,
			Groups:   req.Principal.Groups,
			TokenID:  req.Principal.TokenID,
			IssuedAt: req.Principal.IssuedAt,
		}
		if len(simPrincipal.Roles) == 0 {
			simPrincipal.Roles = []string{auth.RoleUser}
		}
		if len(req.Principal.EmbeddedGrants) > 0 {
			var eg []auth.EmbeddedGrant
			if err := json.Unmarshal(req.Principal.EmbeddedGrants, &eg); err == nil {
				simPrincipal.EmbeddedGrants = eg
			}
		}
	}

	// Resolve target ResourceDesc from Mesh registry (by externalId or nodeId) or inline labels.
	var res grant.ResourceDesc
	if s.deps.Mesh != nil {
		if strings.TrimSpace(req.ExternalID) != "" {
			if n, err := s.deps.Mesh.GetByExternalID(r.Context(), auth.Principal{
				TenantID: simPrincipal.TenantID,
				UserID:   simPrincipal.UserID,
				Roles:    []string{auth.RoleAdmin},
			}, ids.ExternalID(strings.TrimSpace(req.ExternalID))); err == nil {
				res = meshNodeToResourceDesc(n)
			}
		} else if strings.TrimSpace(req.NodeID) != "" {
			ownerUser := ids.UserID(strings.TrimSpace(req.OwnerUserID))
			if ownerUser != "" {
				if n, err := s.deps.Mesh.Get(r.Context(), ids.NodeKey{
					Owner:  ids.Owner{TenantID: simPrincipal.TenantID, UserID: ownerUser},
					NodeID: ids.NodeID(strings.TrimSpace(req.NodeID)),
				}); err == nil {
					res = meshNodeToResourceDesc(n)
				}
			} else if batch, err := s.deps.Mesh.BatchGet(r.Context(), auth.Principal{
				TenantID: simPrincipal.TenantID,
				UserID:   simPrincipal.UserID,
				Roles:    []string{auth.RoleAdmin},
			}, mesh.BatchQuery{NodeIDs: []ids.NodeID{ids.NodeID(strings.TrimSpace(req.NodeID))}}); err == nil && len(batch) > 0 {
				res = meshNodeToResourceDesc(batch[0])
			}
		}
	}
	if res.NodeKey.NodeID == "" {
		ownerUser := ids.UserID(strings.TrimSpace(req.OwnerUserID))
		res = grant.ResourceDesc{
			NodeKey: ids.NodeKey{
				Owner:  ids.Owner{TenantID: simPrincipal.TenantID, UserID: ownerUser},
				NodeID: ids.NodeID(strings.TrimSpace(req.NodeID)),
			},
			ExternalID: ids.ExternalID(strings.TrimSpace(req.ExternalID)),
			Labels:     req.Labels,
		}
	} else if len(req.Labels) > 0 {
		merged := make(map[string]string, len(res.Labels)+len(req.Labels))
		for k, v := range res.Labels {
			merged[k] = v
		}
		for k, v := range req.Labels {
			merged[k] = v
		}
		res.Labels = merged
	}

	dec, err := gs.Simulate(r.Context(), grant.AuthzRequest{
		Principal:  simPrincipal,
		Resource:   res,
		Capability: strings.TrimSpace(req.Capability),
		Protocol:   strings.TrimSpace(req.Protocol),
		SessionID:  strings.TrimSpace(req.SessionID),
	})
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, controlv1.PolicySimulateResponse{
		Allowed:         dec.Allowed,
		Outcome:         string(dec.Outcome),
		DecisionID:      dec.DecisionID,
		Preset:          string(dec.Preset),
		Role:            string(dec.Role),
		Capabilities:    dec.Capabilities,
		Protocols:       dec.Protocols,
		AllowedRoots:    dec.AllowedRoots,
		AllowedSessions: dec.AllowedSessions,
		AllowTerminal:   dec.AllowTerminal,
		MatchedRule:     dec.MatchedRule,
		Source:          string(dec.Source),
		Reason:          dec.Reason,
	})
}

// GET /v1/policy/presets — returns the 4 built-in one-click presets & 7 atomic capabilities.
func (s *HTTPServer) handlePolicyPresets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"presets":      grant.AllPresets(),
		"capabilities": grant.AllAtomicCapabilities,
	})
}

func meshNodeToResourceDesc(n mesh.Node) grant.ResourceDesc {
	return grant.ResourceDesc{
		NodeKey:      n.Key,
		ExternalID:   n.ExternalID,
		Kind:         string(n.Kind),
		Labels:       n.Labels,
		Capabilities: n.Capabilities,
		Banned:       n.Banned,
	}
}
