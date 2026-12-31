package auth

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

// Errors.
var (
	ErrUnauthenticated = errors.New("auth: unauthenticated")
	ErrForbidden       = errors.New("auth: forbidden")
)

// Kind identifies a provider implementation.
type Kind string

const (
	KindBuiltin    Kind = "builtin"
	KindOIDC       Kind = "oidc"
	KindJWTJWKS    Kind = "jwt-jwks"
	KindIntrospect Kind = "introspect"
)

// Well-known roles.
const (
	RoleService = "service" // server-to-server (intents, webhooks admin)
	RoleUser    = "user"
	RoleNode    = "node" // an edge MeshNode acting on its own behalf
	RoleAdmin   = "admin"
)

// EmbeddedGrant is a zero-callback L1 permission grant carried inside a signed JWT (`peer_grants`).
type EmbeddedGrant struct {
	NodeID          string            `json:"nodeId,omitempty"`
	ExternalID      string            `json:"externalId,omitempty"`
	Labels          map[string]string `json:"labels,omitempty"`
	Preset          string            `json:"preset,omitempty"`
	Role            string            `json:"role,omitempty"`
	Capabilities    []string          `json:"capabilities,omitempty"`
	Protocols       []string          `json:"protocols,omitempty"`
	AllowedRoots    []string          `json:"allowedRoots,omitempty"`
	AllowedSessions []string          `json:"allowedSessions,omitempty"`
	AllowTerminal   *bool             `json:"allowTerminal,omitempty"`
	Effect          string            `json:"effect,omitempty"` // allow (default) | deny
	ExpiresAt       time.Time         `json:"expiresAt,omitempty"`
}

// Principal is the normalized caller identity.
type Principal struct {
	TenantID       ids.TenantID
	UserID         ids.UserID
	Subject        string
	Roles          []string
	Groups         []string
	DisplayMeta    map[string]any
	Attrs          map[string]any
	AuthSource     string
	TokenID        string
	IssuedAt       time.Time
	ExpiresAt      time.Time
	EmbeddedGrants []EmbeddedGrant
}

// Provider authenticates an HTTP request.
type Provider interface {
	Name() string
	Authenticate(ctx context.Context, r *http.Request) (Principal, error)
}

// TokenIssuer is implemented by the builtin provider for edge pairing (device code flow).
type TokenIssuer interface {
	Issue(ctx context.Context, p Principal, ttl time.Duration) (string, error)
}

type principalKey struct{}

// ContextKey is the context key under which middleware stores the Principal.
var ContextKey = principalKey{}
