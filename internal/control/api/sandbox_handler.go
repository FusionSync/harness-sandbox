package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/scheduler"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/controlv1"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

func (s *HTTPServer) handleUpsertIntent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	if s.deps.Scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "no_scheduler", "scheduler not configured")
		return
	}
	p, _ := auth.FromContext(r.Context())
	var req controlv1.SandboxIntent
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}

	owner := ids.Owner{TenantID: ids.TenantID(req.Owner.TenantID), UserID: ids.UserID(req.Owner.UserID)}
	if owner.TenantID == "" {
		owner.TenantID = p.TenantID
	}
	if owner.UserID == "" {
		owner.UserID = p.UserID
	}
	if owner != p.Owner() && !p.HasRole(auth.RoleService) && !p.HasRole(auth.RoleAdmin) {
		writeError(w, http.StatusForbidden, "forbidden", "cannot create intent for another owner")
		return
	}

	backend := scheduler.BackendKind(req.Pool)
	if backend == "" {
		backend = scheduler.BackendSharedPool
	}
	saved, err := s.deps.Scheduler.Upsert(r.Context(), scheduler.Intent{
		SandboxID:     ids.SandboxID(req.SandboxID),
		ExternalID:    ids.ExternalID(req.ExternalID),
		NodeID:        ids.NodeID(req.NodeID),
		Owner:         owner,
		Mode:          req.Mode,
		Desired:       scheduler.Desired(req.Desired),
		Backend:       backend,
		Limits:        req.Limits,
		Network:       req.Network,
		Idle:          req.Idle,
		PluginContext: req.PluginContext,
		Labels:        req.Labels,
	})
	if err != nil {
		mapDomainError(w, err)
		return
	}

	obs, _ := s.deps.Scheduler.Status(r.Context(), saved.SandboxID)
	writeJSON(w, http.StatusOK, s.toSandboxView(r.Context(), saved, obs))
}

func (s *HTTPServer) handleListSandboxes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
		return
	}
	ds, ok := s.deps.Scheduler.(*scheduler.DefaultScheduler)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"sandboxes": []controlv1.SandboxView{}, "nextCursor": ""})
		return
	}
	p, _ := auth.FromContext(r.Context())
	var ownerFilter *ids.Owner
	if !p.HasRole(auth.RoleService) && !p.HasRole(auth.RoleAdmin) {
		o := p.Owner()
		ownerFilter = &o
	}
	cursor := r.URL.Query().Get("cursor")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))

	intents, nextCursor, err := ds.ListIntents(r.Context(), ownerFilter, cursor, limit)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	views := make([]controlv1.SandboxView, 0, len(intents))
	for _, in := range intents {
		obs, _ := s.deps.Scheduler.Status(r.Context(), in.SandboxID)
		views = append(views, s.toSandboxView(r.Context(), in, obs))
	}
	writeJSON(w, http.StatusOK, map[string]any{"sandboxes": views, "nextCursor": nextCursor})
}

func (s *HTTPServer) handleSandboxSubroute(w http.ResponseWriter, r *http.Request) {
	if s.deps.Scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "no_scheduler", "scheduler not configured")
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/v1/sandboxes/")
	if rest == "" {
		writeError(w, http.StatusNotFound, "not_found", "missing sandbox id")
		return
	}

	var sandboxID, action, subPath string
	if idx := strings.IndexByte(rest, '/'); idx < 0 {
		sandboxID = rest
	} else {
		sandboxID = rest[:idx]
		after := rest[idx+1:]
		if subIdx := strings.IndexByte(after, '/'); subIdx < 0 {
			action = after
		} else {
			action = after[:subIdx]
			subPath = after[subIdx:]
		}
	}

	id := ids.SandboxID(sandboxID)

	// Data-plane proxy: /v1/sandboxes/{id}/proxy/*
	if action == "proxy" {
		if subPath == "" {
			subPath = "/"
		}
		s.proxy.ServeProxy(w, r, id, subPath)
		return
	}

	// Enforce ownership for lifecycle routes.
	p, _ := auth.FromContext(r.Context())
	if !s.canManageSandbox(r.Context(), p, id) {
		writeError(w, http.StatusForbidden, "forbidden", "not allowed for sandbox")
		return
	}

	switch action {
	case "":
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
			return
		}
		s.writeSandboxView(w, r, id)
	case "ensure":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		if _, err := s.deps.Scheduler.Ensure(r.Context(), id); err != nil {
			mapDomainError(w, err)
			return
		}
		s.writeSandboxView(w, r, id)
	case "suspend":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		if err := s.deps.Scheduler.Suspend(r.Context(), id); err != nil {
			mapDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case "stop":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		if err := s.deps.Scheduler.Stop(r.Context(), id); err != nil {
			mapDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case "revoke":
		if r.Method != http.MethodPost && r.Method != http.MethodDelete {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		// Immediately cut all live control-plane data-plane streams/WS (<2s target).
		s.proxy.CloseAll(string(id))
		if err := s.deps.Scheduler.Revoke(r.Context(), id); err != nil {
			mapDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		writeError(w, http.StatusNotFound, "not_found", "unknown sandbox action")
	}
}

func (s *HTTPServer) handleTunnelProxy(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/v1/tunnel/")
	if rest == "" {
		writeError(w, http.StatusNotFound, "not_found", "missing sandbox id")
		return
	}
	var sandboxID, subPath string
	if idx := strings.IndexByte(rest, '/'); idx < 0 {
		sandboxID = rest
		subPath = "/"
	} else {
		sandboxID = rest[:idx]
		subPath = rest[idx:]
	}
	s.proxy.ServeProxy(w, r, ids.SandboxID(sandboxID), subPath)
}

func (s *HTTPServer) writeSandboxView(w http.ResponseWriter, r *http.Request, id ids.SandboxID) {
	obs, err := s.deps.Scheduler.Status(r.Context(), id)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	var in scheduler.Intent
	if ds, ok := s.deps.Scheduler.(*scheduler.DefaultScheduler); ok {
		in, _ = ds.GetIntent(r.Context(), id)
	}
	writeJSON(w, http.StatusOK, s.toSandboxView(r.Context(), in, obs))
}

func (s *HTTPServer) toSandboxView(ctx context.Context, in scheduler.Intent, obs scheduler.Observed) controlv1.SandboxView {
	sbID := obs.SandboxID
	if sbID == "" {
		sbID = in.SandboxID
	}
	v := controlv1.SandboxView{
		SandboxID:  string(sbID),
		Owner:      controlv1.Owner{TenantID: string(in.Owner.TenantID), UserID: string(in.Owner.UserID)},
		Desired:    controlv1.DesiredState(in.Desired),
		Observed:   obs.State,
		Generation: in.Generation,
		NodeID:     s.resolveSandboxNodeID(ctx, in, sbID),
		TunnelBase: s.tunnelBase(string(sbID)),
		UpdatedAt:  obs.LastSeenAt,
	}
	if v.Observed == "" {
		v.Observed = supervisorv1.SlotFree
	}
	if obs.Placement != nil {
		v.LeaseEpoch = int64(obs.Placement.Epoch)
		v.Pod = string(obs.Placement.Pod)
		v.Slot = int(obs.Placement.Slot)
	}
	return v
}

// resolveSandboxNodeID resolves the associated MeshNode ID via explicit NodeID,
// SandboxRef linkage, or ExternalID instead of hardcoding NodeID == SandboxID.
func (s *HTTPServer) resolveSandboxNodeID(ctx context.Context, in scheduler.Intent, sbID ids.SandboxID) string {
	if in.NodeID != "" {
		return string(in.NodeID)
	}
	if s.deps.Mesh != nil {
		if finder, ok := s.deps.Mesh.(interface {
			FindBySandboxID(ctx context.Context, owner ids.Owner, sandboxID ids.SandboxID) (mesh.Node, bool, error)
		}); ok {
			if node, found, err := finder.FindBySandboxID(ctx, in.Owner, sbID); err == nil && found {
				return string(node.Key.NodeID)
			}
		}
		if in.ExternalID != "" {
			if node, err := s.deps.Mesh.GetByExternalID(ctx, auth.Principal{
				TenantID: in.Owner.TenantID,
				UserID:   in.Owner.UserID,
				Roles:    []string{auth.RoleService},
			}, in.ExternalID); err == nil {
				return string(node.Key.NodeID)
			}
		}
	}
	return ""
}

func (s *HTTPServer) tunnelBase(sandboxID string) string {
	path := "/v1/sandboxes/" + sandboxID + "/proxy"
	if s.publicBaseURL != "" {
		return s.publicBaseURL + path
	}
	return path
}

func (s *HTTPServer) canManageSandbox(ctx context.Context, p auth.Principal, id ids.SandboxID) bool {
	if p.HasRole(auth.RoleService) || p.HasRole(auth.RoleAdmin) {
		return true
	}
	ds, ok := s.deps.Scheduler.(*scheduler.DefaultScheduler)
	if !ok {
		return true
	}
	in, err := ds.GetIntent(ctx, id)
	if err != nil {
		return true // let downstream return 404 NotFound
	}
	return in.Owner == p.Owner()
}
