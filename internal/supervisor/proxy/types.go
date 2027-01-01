package proxy

import (
	"net/http"
	"time"
)

// Role headers injected toward Gatekeeper (values signed by fusion-control).
const (
	HeaderRole            = "X-Fusion-Role"
	HeaderUserID          = "X-Fusion-User-Id"
	HeaderAllowedSessions = "X-Fusion-Allowed-Sessions"
	HeaderAllowedPaths    = "X-Fusion-Allowed-Paths"
	HeaderRoleSignature   = "X-Fusion-Role-Signature"
)

// StripInbound lists header names/prefixes removed from every inbound request.
var StripInbound = []string{"Authorization", "Cookie", "X-Fusion-"}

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

// Proxy serves /v1/slots/{id}/proxy/* and supports mass connection close.
type Proxy interface {
	// Handler serves proxied requests; the sandbox id is taken from the route.
	Handler() http.Handler
	// CloseAll closes every live connection of a sandbox (WS close code 1008, TCP RST).
	CloseAll(sandboxID string) int
	Stats(sandboxID string) Stats
}
