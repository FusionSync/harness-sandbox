package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	southboundv1 "github.com/FusionSync/harness-control/pkg/southbound/v1"
	pkgmetrics "github.com/harness-sandbox/harness-sandbox/internal/pkg/metrics"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/probe"
)

func TestBearerAuthAndReadyz(t *testing.T) {
	rev := secret.NewRevealer()
	auth := NewBearerAuthenticator(rev.FromBytes([]byte("top-secret-api-key")))

	srv := NewServer(Deps{
		Probe: probe.Result{
			Level:   southboundv1.IsolationL3,
			Reasons: []string{"bwrap unavailable"},
		},
		Metrics: pkgmetrics.NewRegistry(),
		Auth:    auth,
	}, southboundv1.ModeAutonomousAgent)

	// /healthz is unauthenticated 200.
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/healthz status = %d", rec.Code)
	}

	// /readyz returns 503 when probe fails default mode.
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("/readyz status = %d, want 503", rec.Code)
	}

	// /v1/metrics requires valid bearer token.
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/v1/metrics", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth /v1/metrics = %d, want 401", rec.Code)
	}

	req := httptest.NewRequest("GET", "/v1/metrics", nil)
	req.Header.Set("Authorization", "Bearer top-secret-api-key")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth /v1/metrics = %d, want 200", rec.Code)
	}
}
