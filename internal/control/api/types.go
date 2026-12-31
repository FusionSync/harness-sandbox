package api

import (
	"net/http"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/autoscale"
	"github.com/harness-sandbox/harness-sandbox/internal/control/grant"
	"github.com/harness-sandbox/harness-sandbox/internal/control/ice"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/scheduler"
	"github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/metrics"
)

// Deps are the collaborators wired by cmd/harness-control.
type Deps struct {
	Auth      auth.Provider
	Mesh      mesh.Registry
	ICE       ice.Issuer
	Grants    grant.Service
	Signal    signal.Router
	Hub       signal.Hub
	Scheduler scheduler.Scheduler
	Scaler    autoscale.Calculator
	ScaleSrc  autoscale.Source
	Watermark autoscale.Watermark
	Metrics   metrics.Registry
}

// Server builds the handler trees.
type Server interface {
	// Handler is the full /v1 tree.
	Handler() http.Handler
	// MeshHandler serves meshv1 sub-paths relative to any prefix (reused by compat).
	MeshHandler() http.Handler
}
