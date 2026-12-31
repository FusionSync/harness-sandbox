package api

import (
	"net/http"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/metrics"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/probe"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/proxy"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/slot"
)

// Authenticator validates northbound callers.
type Authenticator interface {
	Authenticate(r *http.Request) error
}

// Deps are the collaborators wired by cmd/harness-supervisor.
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
