package api

import (
	"net/http"

	"github.com/FusionSync/fusion-supervisor/internal/pkg/metrics"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/probe"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/proxy"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/slot"
)

// Authenticator validates northbound callers.
type Authenticator interface {
	Authenticate(r *http.Request) error
}

// Deps are the collaborators wired by cmd/fusion-supervisor.
type Deps struct {
	Slots   slot.Manager
	Proxy   proxy.Proxy
	Probe   probe.Result
	Metrics metrics.Registry
	Auth    Authenticator
}

// Server builds the HTTP handler tree.
type Server interface {
	Handler() http.Handler
}
