package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/probe"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/slot"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

// ErrUnauthenticated is returned by Authenticator when credentials are missing or invalid.
var ErrUnauthenticated = errors.New("api: unauthenticated")

// BearerAuthenticator validates Authorization: Bearer <token> in constant time.
type BearerAuthenticator struct {
	key secret.Secret
}

// NewBearerAuthenticator constructs a BearerAuthenticator from a Secret.
func NewBearerAuthenticator(key secret.Secret) *BearerAuthenticator {
	return &BearerAuthenticator{key: key}
}

// NewBearerAuthenticatorFromFile loads the bearer key from a file path (never an env value).
func NewBearerAuthenticatorFromFile(path string) (*BearerAuthenticator, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("api: read bearer key file %q: %w", path, err)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("api: bearer key file %q is empty", path)
	}
	rev := secret.NewRevealer()
	s := rev.FromBytes(trimmed)
	secret.Zeroize(raw)
	return &BearerAuthenticator{key: s}, nil
}

// Authenticate verifies Authorization: Bearer <key> using constant-time compare.
func (a *BearerAuthenticator) Authenticate(r *http.Request) error {
	if a == nil || a.key.IsZero() {
		return ErrUnauthenticated
	}
	authz := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(authz) <= len(prefix) || !strings.EqualFold(authz[:len(prefix)], prefix) {
		return ErrUnauthenticated
	}
	provided := []byte(authz[len(prefix):])
	if !a.key.EqualBytes(provided) {
		return ErrUnauthenticated
	}
	return nil
}

// MTLSAuthenticator validates verified client TLS certificates.
type MTLSAuthenticator struct{}

// Authenticate succeeds only if the request arrived over TLS with a verified client chain.
func (MTLSAuthenticator) Authenticate(r *http.Request) error {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
		return ErrUnauthenticated
	}
	return nil
}

type statusProvider interface {
	Status(ctx context.Context, sandboxID string) (supervisorv1.SandboxStatus, error)
}

// HTTPServer implements Server for the supervisor northbound API.
type HTTPServer struct {
	deps        Deps
	defaultMode supervisorv1.Mode
	mux         *http.ServeMux
}

// NewServer constructs the northbound HTTP server.
func NewServer(deps Deps, defaultMode supervisorv1.Mode) *HTTPServer {
	if defaultMode == "" {
		defaultMode = supervisorv1.ModeCloudHost
	}
	s := &HTTPServer{
		deps:        deps,
		defaultMode: defaultMode,
		mux:         http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

// Handler returns the root http.Handler.
func (s *HTTPServer) Handler() http.Handler {
	return s.mux
}

func (s *HTTPServer) registerRoutes() {
	// Probes (unauthenticated for kubelet).
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /readyz", s.handleReadyz)

	// Authenticated /v1 API.
	s.mux.Handle("POST /v1/sandboxes", s.withAuth(http.HandlerFunc(s.handleEnsure)))
	s.mux.Handle("GET /v1/sandboxes/{id}", s.withAuth(http.HandlerFunc(s.handleGet)))
	s.mux.Handle("DELETE /v1/sandboxes/{id}", s.withAuth(http.HandlerFunc(s.handleDelete)))
	s.mux.Handle("POST /v1/sandboxes/{id}/drain", s.withAuth(http.HandlerFunc(s.handleDrain)))
	s.mux.Handle("POST /v1/sandboxes/{id}/control/{action}", s.withAuth(http.HandlerFunc(s.handleControl)))
	s.mux.Handle("GET /v1/capacity", s.withAuth(http.HandlerFunc(s.handleCapacity)))
	s.mux.Handle("GET /v1/metrics", s.withAuth(http.HandlerFunc(s.handleMetrics)))

	// Data-plane proxy: ANY method + WebSocket Upgrade.
	if s.deps.Proxy != nil {
		s.mux.Handle("/v1/sandboxes/{id}/proxy", s.withAuth(s.deps.Proxy.Handler()))
		s.mux.Handle("/v1/sandboxes/{id}/proxy/{path...}", s.withAuth(s.deps.Proxy.Handler()))
	}
}

func (s *HTTPServer) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.deps.Auth != nil {
			if err := s.deps.Auth.Authenticate(r); err != nil {
				writeError(w, http.StatusUnauthorized, supervisorv1.ErrorCodeUnauthenticated, "unauthorized")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *HTTPServer) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *HTTPServer) handleReadyz(w http.ResponseWriter, _ *http.Request) {
	var reasons []string
	if s.deps.Slots != nil && s.deps.Slots.Capacity().Draining {
		reasons = append(reasons, "supervisor is draining")
	}
	if !probe.Ready(s.deps.Probe, s.defaultMode) {
		reasons = append(reasons, s.deps.Probe.Reasons...)
		if len(reasons) == 0 {
			reasons = append(reasons, fmt.Sprintf("default mode %q not permitted by isolation level %q", s.defaultMode, s.deps.Probe.Level))
		}
	}
	if len(reasons) > 0 {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status":  "not_ready",
			"reasons": reasons,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ready",
		"isolationLevel": s.deps.Probe.Level,
	})
}

func (s *HTTPServer) handleEnsure(w http.ResponseWriter, r *http.Request) {
	var req supervisorv1.EnsureRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 2<<20))
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, supervisorv1.ErrorCodeConflict, "invalid json request body")
		return
	}

	sl, err := s.deps.Slots.Ensure(r.Context(), req)
	if err != nil {
		writeMappedError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, supervisorv1.EnsureResponse{
		SandboxID:      sl.SandboxID,
		Slot:           sl.Index,
		State:          sl.State,
		IsolationLevel: s.deps.Probe.Level,
		ProxyBase:      fmt.Sprintf("/v1/sandboxes/%s/proxy", sl.SandboxID),
	})
}

func (s *HTTPServer) handleGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if sp, ok := s.deps.Slots.(statusProvider); ok {
		st, err := sp.Status(r.Context(), id)
		if err != nil {
			writeMappedError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, st)
		return
	}

	sl, ok := s.deps.Slots.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, supervisorv1.ErrorCodeNotFound, "sandbox not found")
		return
	}
	writeJSON(w, http.StatusOK, supervisorv1.SandboxStatus{
		SandboxID:      sl.SandboxID,
		Generation:     sl.Generation,
		Slot:           sl.Index,
		State:          sl.State,
		Mode:           sl.Mode,
		Network:        sl.Network,
		IsolationLevel: s.deps.Probe.Level,
		LeaseEpoch:     sl.LeaseEpoch,
		StartedAt:      sl.StartedAt,
		LastActiveAt:   sl.LastActiveAt,
	})
}

func (s *HTTPServer) handleDrain(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req supervisorv1.DrainRequest
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
	}
	deadline := time.Duration(req.DeadlineSeconds) * time.Second
	if err := s.deps.Slots.Drain(r.Context(), id, deadline); err != nil {
		writeMappedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "drained"})
}

func (s *HTTPServer) handleDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	force := strings.EqualFold(r.URL.Query().Get("force"), "true") || r.URL.Query().Get("force") == "1"
	if force {
		if err := s.deps.Slots.Revoke(r.Context(), id); err != nil {
			writeMappedError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
		return
	}
	if err := s.deps.Slots.Drain(r.Context(), id, 0); err != nil {
		writeMappedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
}

func (s *HTTPServer) handleControl(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	action := supervisorv1.ControlAction(r.PathValue("action"))
	switch action {
	case supervisorv1.ControlAuth, supervisorv1.ControlBootstrap:
	default:
		writeError(w, http.StatusForbidden, supervisorv1.ErrorCodeModeRejected, "control action not allowed")
		return
	}

	ctrl, err := s.deps.Slots.Control(id)
	if err != nil {
		writeMappedError(w, err)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, supervisorv1.ErrorCodeInternal, "failed to read body")
		return
	}
	defer secret.Zeroize(body)

	out, err := ctrl.Forward(r.Context(), action, body)
	if err != nil {
		writeError(w, http.StatusBadGateway, supervisorv1.ErrorCodeInternal, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

func (s *HTTPServer) handleCapacity(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Slots.Capacity())
}

func (s *HTTPServer) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if s.deps.Metrics == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.deps.Metrics.ServeHTTP(w, r)
}

func writeMappedError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, slot.ErrNotFound):
		writeError(w, http.StatusNotFound, supervisorv1.ErrorCodeNotFound, err.Error())
	case errors.Is(err, slot.ErrStaleEpoch):
		writeError(w, http.StatusConflict, supervisorv1.ErrorCodeStaleEpoch, err.Error())
	case errors.Is(err, slot.ErrConflict), errors.Is(err, slot.ErrInvalidTransition):
		writeError(w, http.StatusConflict, supervisorv1.ErrorCodeConflict, err.Error())
	case errors.Is(err, slot.ErrNoCapacity):
		writeError(w, http.StatusServiceUnavailable, supervisorv1.ErrorCodeNoCapacity, err.Error())
	case errors.Is(err, slot.ErrDraining), errors.Is(err, slot.ErrNotReady):
		writeError(w, http.StatusServiceUnavailable, supervisorv1.ErrorCodeDraining, err.Error())
	case errors.Is(err, slot.ErrInvalidMount), errors.Is(err, slot.ErrInvalidSandboxID):
		writeError(w, http.StatusBadRequest, supervisorv1.ErrorCodeInvalidMount, err.Error())
	case errors.Is(err, slot.ErrModeRejected):
		writeError(w, http.StatusForbidden, supervisorv1.ErrorCodeModeRejected, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, supervisorv1.ErrorCodeInternal, err.Error())
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code supervisorv1.ErrorCode, msg string) {
	writeJSON(w, status, supervisorv1.Error{Code: code, Message: msg})
}
