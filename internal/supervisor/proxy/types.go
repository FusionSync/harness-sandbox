package proxy

import (
	"net/http"
	"time"
)

// Role headers injected toward Gatekeeper (values signed by harness-control).
const (
	HeaderRole            = "X-Harness-Role"
	HeaderUserID          = "X-Harness-User-Id"
	HeaderAllowedSessions = "X-Harness-Allowed-Sessions"
	HeaderAllowedPaths    = "X-Harness-Allowed-Paths"
	HeaderRoleSignature   = "X-Harness-Role-Signature"
)

// StripInbound lists header names/prefixes removed from every inbound request.
var StripInbound = []string{"Authorization", "Cookie", "X-Harness-"}

// Role is the Gatekeeper role of a data-plane caller.
type Role string

const (
	RoleOwner     Role = "owner"
	RoleAppLocked Role = "app_locked"
	RoleGuest     Role = "guest"
)

// Stats are live counters of one sandbox.
type Stats struct {
	InflightHTTP int64
	LiveWS       int64
	BytesIn      int64
	BytesOut     int64
	LastByteAt   time.Time
}

// Proxy serves /v1/sandboxes/{id}/proxy/* and supports mass connection close.
type Proxy interface {
	// Handler serves proxied requests; the sandbox id is taken from the route.
	Handler() http.Handler
	// CloseAll closes every live connection of a sandbox (WS close code 1008, TCP RST).
	CloseAll(sandboxID string) int
	Stats(sandboxID string) Stats
}
