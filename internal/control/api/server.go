package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/autoscale"
	"github.com/harness-sandbox/harness-sandbox/internal/control/grant"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/scheduler"
	"github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/controlv1"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/meshv1"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

// WakeHelper is the optional wake coordinator interface consumed by api for
// synchronous data-plane auto-wake and pending-wake autoscale reporting.
type WakeHelper interface {
	WakeSandbox(ctx context.Context, sandboxID ids.SandboxID) (scheduler.Placement, error)
	PendingWakes() int
}

// PairingService is implemented by auth.BuiltinProvider for `--pair` enrollment.
type PairingService interface {
	StartPairing(ctx context.Context, owner ids.Owner, ttl time.Duration) (auth.PairingCode, error)
	ExchangePairingCode(ctx context.Context, code string, nodeSubject string, tokenTTL time.Duration) (string, auth.Principal, error)
}

// Option customizes HTTPServer.
type Option func(*HTTPServer)

// WithWakeHelper attaches a WakeHelper for data-plane auto-wake and pending wakes metric.
func WithWakeHelper(w WakeHelper) Option {
	return func(s *HTTPServer) {
		s.wake = w
	}
}

// WithSupervisorPool attaches the SupervisorPool for /v1/supervisors/* endpoints.
func WithSupervisorPool(p *scheduler.SupervisorPool) Option {
	return func(s *HTTPServer) {
		s.pool = p
	}
}

// WithSupervisorBearer configures the Bearer token used when proxying data-plane
// traffic from harness-control to harness-supervisor.
func WithSupervisorBearer(tok secret.Secret, rev secret.Revealer) Option {
	return func(s *HTTPServer) {
		s.supBearer = tok
		if rev != nil {
			s.revealer = rev
		}
	}
}

// WithPairing attaches a PairingService for /v1/pair/* routes.
func WithPairing(p PairingService) Option {
	return func(s *HTTPServer) {
		s.pairing = p
	}
}

// WithPublicBaseURL sets the advertised base URL for tunnelBase responses.
func WithPublicBaseURL(u string) Option {
	return func(s *HTTPServer) {
		s.publicBaseURL = strings.TrimRight(strings.TrimSpace(u), "/")
	}
}

// WithConsole mounts the embedded open-source /console web UI handler.
func WithConsole(h http.Handler) Option {
	return func(s *HTTPServer) {
		s.console = h
	}
}

// HTTPServer implements Server.
type HTTPServer struct {
	deps          Deps
	wake          WakeHelper
	pool          *scheduler.SupervisorPool
	pairing       PairingService
	supBearer     secret.Secret
	revealer      secret.Revealer
	publicBaseURL string
	console       http.Handler
	proxy         *dataPlaneProxy

	rootMux *http.ServeMux
	meshMux *http.ServeMux
}

// NewServer builds the harness-control northbound HTTP server.
func NewServer(deps Deps, opts ...Option) *HTTPServer {
	s := &HTTPServer{
		deps:     deps,
		revealer: secret.NewRevealer(),
	}
	for _, opt := range opts {
		opt(s)
	}
	if s.pairing == nil {
		if ps, ok := deps.Auth.(PairingService); ok {
			s.pairing = ps
		}
	}
	s.proxy = newDataPlaneProxy(s)
	s.meshMux = s.buildMeshMux()
	s.rootMux = s.buildRootMux()
	return s
}

// CloseProxyConnections immediately severs all live control-plane data-plane
// proxy streams and WebSockets for sandboxID (sending WS close code 1008).
func (s *HTTPServer) CloseProxyConnections(sandboxID ids.SandboxID) int {
	return s.proxy.CloseAll(string(sandboxID))
}

// CloseProxyConnectionsByOwner immediately severs all live data-plane proxy streams
// initiated by owner (used by the sub-2s principal revocation kill switch).
func (s *HTTPServer) CloseProxyConnectionsByOwner(owner ids.Owner) int {
	return s.proxy.CloseByOwner(owner)
}

// Handler returns the complete northbound /v1 HTTP handler tree.
func (s *HTTPServer) Handler() http.Handler {
	return s.rootMux
}

// MeshHandler returns the prefix-agnostic meshv1 HTTP handler (reused by compat).
func (s *HTTPServer) MeshHandler() http.Handler {
	return s.meshMux
}

func (s *HTTPServer) buildRootMux() *http.ServeMux {
	mux := http.NewServeMux()

	// Unauthenticated health and metrics endpoints.
	mux.HandleFunc(controlv1.RouteHealthz, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc(controlv1.RouteReadyz, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	if s.deps.Metrics != nil {
		mux.Handle(controlv1.RouteMetrics, s.deps.Metrics)
		mux.Handle("/metrics", s.deps.Metrics)
	}

	// Built-in WebSocket signaling hub (authenticates via channel token).
	if s.deps.Hub != nil && s.deps.Hub.Handler() != nil {
		mux.Handle("/v1/signal/ws", s.deps.Hub.Handler())
		mux.Handle(meshv1.PrefixV1+"/signal/ws", s.deps.Hub.Handler())
	}

	// Unauthenticated pairing code exchange (`--pair`).
	mux.HandleFunc("/v1/pair/exchange", s.handlePairExchange)

	// Embedded open-source /console web UI (static assets only; consumes public /v1/* APIs).
	if s.console != nil {
		mux.Handle("/console", s.console)
		mux.Handle("/console/", s.console)
	}

	// Authenticated routes.
	mux.Handle("/v1/pair/start", s.withAuth(http.HandlerFunc(s.handlePairStart)))
	mux.Handle(controlv1.RouteIntents, s.withAuth(http.HandlerFunc(s.handleUpsertIntent)))
	mux.Handle(controlv1.RouteSandboxes, s.withAuth(http.HandlerFunc(s.handleListSandboxes)))
	mux.Handle("/v1/sandboxes/", s.withAuth(http.HandlerFunc(s.handleSandboxSubroute)))
	mux.Handle("/v1/tunnel/", s.withAuth(http.HandlerFunc(s.handleTunnelProxy)))
	mux.Handle(controlv1.RouteNodes, s.withAuth(http.HandlerFunc(s.handleListNodes)))
	mux.Handle(controlv1.RouteNodesBatchStatus, s.withAuth(http.HandlerFunc(s.handleNodesBatchStatus)))
	mux.Handle("/v1/nodes/", s.withAuth(http.HandlerFunc(s.handleNodeSubroute)))
	mux.Handle(controlv1.RouteTopology, s.withAuth(http.HandlerFunc(s.handleTopology)))
	mux.Handle("/v1/grants", s.withAuth(http.HandlerFunc(s.handleGrants)))
	mux.Handle("/v1/grants/", s.withAuth(http.HandlerFunc(s.handleGrantSubroute)))
	mux.Handle("/v1/principals/", s.withAuth(http.HandlerFunc(s.handlePrincipalSubroute)))
	mux.Handle(controlv1.RoutePolicySimulate, s.withAuth(http.HandlerFunc(s.handlePolicySimulate)))
	mux.Handle(controlv1.RoutePolicyPresets, s.withAuth(http.HandlerFunc(s.handlePolicyPresets)))
	mux.Handle("/v1/supervisors", s.withAuth(http.HandlerFunc(s.handleSupervisors)))
	mux.Handle("/v1/supervisors/", s.withAuth(http.HandlerFunc(s.handleSupervisorSubroute)))

	// Autoscale / KEDA metrics-api endpoints.
	mux.Handle(controlv1.RouteScalerMetrics, http.HandlerFunc(s.handleScalerMetrics))
	mux.Handle("/v1/autoscale/metrics", http.HandlerFunc(s.handleAutoscaleSummary))
	mux.Handle("/v1/autoscale/deletion-costs", http.HandlerFunc(s.handleDeletionCosts))

	// Mount /v1/mesh/* using the shared MeshHandler.
	mux.Handle(meshv1.PrefixV1+"/", http.StripPrefix(meshv1.PrefixV1, s.meshMux))

	return mux
}

func (s *HTTPServer) withAuth(next http.Handler) http.Handler {
	if s.deps.Auth == nil {
		return next
	}
	checkedNext := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gs, ok := s.deps.Grants.(*grant.DefaultService); ok {
			if p, ok := auth.FromContext(r.Context()); ok {
				if revoked, reason := gs.IsPrincipalRevoked(p); revoked {
					writeError(w, http.StatusUnauthorized, "token_revoked", reason)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
	return auth.Middleware(s.deps.Auth, func(w http.ResponseWriter, _ *http.Request, _ error) {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
	})(checkedNext)
}

func (s *HTTPServer) handlePairStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	if s.pairing == nil {
		writeError(w, http.StatusNotImplemented, "not_supported", "pairing only available with builtin auth")
		return
	}
	p, ok := auth.FromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "missing principal")
		return
	}
	var req struct {
		TTLSeconds int `json:"ttlSeconds"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	ttl := time.Duration(req.TTLSeconds) * time.Second
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	pc, err := s.pairing.StartPairing(r.Context(), p.Owner(), ttl)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"code":      pc.Code,
		"expiresAt": pc.ExpiresAt,
	})
}

func (s *HTTPServer) handlePairExchange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	if s.pairing == nil {
		writeError(w, http.StatusNotImplemented, "not_supported", "pairing only available with builtin auth")
		return
	}
	var req struct {
		Code       string `json:"code"`
		NodeID     string `json:"nodeId"`
		TTLSeconds int    `json:"ttlSeconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	ttl := time.Duration(req.TTLSeconds) * time.Second
	tok, princ, err := s.pairing.ExchangePairingCode(r.Context(), req.Code, req.NodeID, ttl)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid_pairing_code", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token":     tok,
		"tenantId":  string(princ.TenantID),
		"userId":    string(princ.UserID),
		"subject":   princ.Subject,
		"expiresAt": princ.ExpiresAt,
	})
}

func (s *HTTPServer) handleScalerMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
		return
	}
	snap, err := s.collectAutoscaleSnapshot(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	calc := s.deps.Scaler
	if calc == nil {
		calc = autoscale.NewCalculator()
	}
	pending := 0
	if s.wake != nil {
		pending = s.wake.PendingWakes()
	}
	if dc, ok := calc.(*autoscale.DefaultCalculator); ok {
		writeJSON(w, http.StatusOK, dc.MetricsWithPending(snap, s.deps.Watermark, pending))
		return
	}
	writeJSON(w, http.StatusOK, calc.Metrics(snap, s.deps.Watermark))
}

func (s *HTTPServer) handleAutoscaleSummary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
		return
	}
	snap, err := s.collectAutoscaleSnapshot(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	pending := 0
	if s.wake != nil {
		pending = s.wake.PendingWakes()
	}
	calc := autoscale.NewCalculator()
	writeJSON(w, http.StatusOK, calc.Summarize(snap, s.deps.Watermark, pending))
}

func (s *HTTPServer) handleDeletionCosts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
		return
	}
	snap, err := s.collectAutoscaleSnapshot(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	calc := s.deps.Scaler
	if calc == nil {
		calc = autoscale.NewCalculator()
	}
	costs := make(map[string]int, len(snap.Pods))
	for _, ps := range snap.Pods {
		costs[ps.Pod] = calc.DeletionCost(ps.Capacity)
	}
	writeJSON(w, http.StatusOK, map[string]any{"deletionCosts": costs})
}

func (s *HTTPServer) collectAutoscaleSnapshot(ctx context.Context) (autoscale.Snapshot, error) {
	if s.deps.ScaleSrc != nil {
		return s.deps.ScaleSrc.Snapshot(ctx)
	}
	if s.deps.Scheduler == nil {
		return autoscale.Snapshot{TakenAt: time.Now().UTC()}, nil
	}
	caps, err := s.deps.Scheduler.Snapshot(ctx)
	if err != nil {
		return autoscale.Snapshot{}, err
	}
	pods := make([]autoscale.PodSample, 0, len(caps))
	for _, c := range caps {
		pods = append(pods, autoscale.PodSample{Pod: string(c.Pod), Capacity: c.Capacity})
	}
	return autoscale.Snapshot{Pods: pods, TakenAt: time.Now().UTC()}, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, controlv1.Error{Code: code, Message: msg})
}

func mapDomainError(w http.ResponseWriter, err error) {
	var supErr *supervisorv1.APIError
	if errors.As(err, &supErr) {
		writeError(w, supErr.StatusCode, string(supErr.Err.Code), supErr.Err.Message)
		return
	}
	switch {
	case errors.Is(err, auth.ErrUnauthenticated):
		writeError(w, http.StatusUnauthorized, "unauthenticated", err.Error())
	case errors.Is(err, mesh.ErrBanned):
		writeError(w, http.StatusForbidden, "node_banned", err.Error())
	case errors.Is(err, mesh.ErrDeviceNetIDMismatch):
		writeError(w, http.StatusBadRequest, "device_net_id_mismatch", err.Error())
	case errors.Is(err, auth.ErrForbidden), errors.Is(err, mesh.ErrScopeViolation):
		writeError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, mesh.ErrNotFound), errors.Is(err, scheduler.ErrNotFound), errors.Is(err, grant.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, mesh.ErrStaleBoot):
		writeError(w, http.StatusConflict, "stale_boot", err.Error())
	case errors.Is(err, grant.ErrStaleRevision):
		writeError(w, http.StatusConflict, "stale_revision", err.Error())
	case errors.Is(err, grant.ErrSSRFBlocked):
		writeError(w, http.StatusBadRequest, "ssrf_blocked", err.Error())
	case errors.Is(err, mesh.ErrBadProof):
		writeError(w, http.StatusUnauthorized, "bad_proof", err.Error())
	case errors.Is(err, scheduler.ErrNoCapacity):
		writeError(w, http.StatusServiceUnavailable, "no_capacity", err.Error())
	case errors.Is(err, scheduler.ErrRevoked):
		writeError(w, http.StatusGone, "revoked", err.Error())
	case errors.Is(err, signal.ErrRejected):
		writeError(w, http.StatusConflict, "signal_rejected", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	}
}
