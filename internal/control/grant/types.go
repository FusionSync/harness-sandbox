package grant

import (
	"context"
	"errors"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

// Errors.
var (
	ErrNotFound     = errors.New("grant: not found")
	ErrInvalidToken = errors.New("grant: ticket invalid or expired")
)

// Role is the Gatekeeper role.
type Role string

const (
	RoleOwner     Role = "owner"
	RoleAppLocked Role = "app_locked"
	RoleGuest     Role = "guest"
)

// Grant shares a node with another principal.
type Grant struct {
	ID        string
	Resource  ids.NodeKey
	Grantee   ids.Owner
	Role      Role
	Scopes    []string // e.g. "sessions:<id>", "files:read"
	ExpiresAt time.Time
	CreatedAt time.Time
}

// TicketClaims are signed into a role ticket.
type TicketClaims struct {
	Node            ids.NodeKey
	Subject         ids.Owner
	Role            Role
	AllowedSessions []string
	AllowedPaths    []string
	ExpiresAt       time.Time
}

// Signer signs/verifies tickets (Ed25519).
type Signer interface {
	Sign(c TicketClaims) (string, error)
	Verify(token string) (TicketClaims, error)
}

// Repository persists grants.
type Repository interface {
	Put(ctx context.Context, g Grant) error
	Delete(ctx context.Context, id string) error
	ListByResource(ctx context.Context, res ids.NodeKey) ([]Grant, error)
	ListByGrantee(ctx context.Context, grantee ids.Owner) ([]Grant, error)
}

// Service is the grant domain service.
type Service interface {
	Create(ctx context.Context, p auth.Principal, g Grant) (Grant, error)
	Revoke(ctx context.Context, p auth.Principal, id string) error
	List(ctx context.Context, p auth.Principal) ([]Grant, error)
	IssueTicket(ctx context.Context, p auth.Principal, node ids.NodeKey, sessionID string) (string, TicketClaims, error)
}
