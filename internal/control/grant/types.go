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
	ErrNotFound      = errors.New("grant: not found")
	ErrInvalidToken  = errors.New("grant: ticket invalid or expired")
	ErrStaleRevision = errors.New("grant: stale policy binding revision")
	ErrSSRFBlocked   = errors.New("grant: policy webhook target blocked by SSRF policy")
)

// Role is the Gatekeeper role.
type Role string

const (
	RoleOwner     Role = "owner"
	RoleAppLocked Role = "app_locked"
	RoleGuest     Role = "guest"
)

// Preset identifies one of the 4 built-in one-click permission presets.
type Preset string

const (
	PresetViewer       Preset = "viewer"
	PresetCollaborator Preset = "collaborator"
	PresetAgentLocked  Preset = "agent_locked"
	PresetOwner        Preset = "owner"
)

// 7 atomic capabilities governed by the progressive permission engine.
const (
	CapConnect       = "connect"
	CapSessionRead   = "session.read"
	CapSessionWrite  = "session.write"
	CapFilesRead     = "files.read"
	CapFilesWrite    = "files.write"
	CapTerminalExec  = "terminal.exec"
	CapSettingsAdmin = "settings.admin"
)

// SubjectType classifies who a PolicyBinding applies to.
type SubjectType string

const (
	SubjectUser    SubjectType = "user"
	SubjectGroup   SubjectType = "group"
	SubjectRole    SubjectType = "role"
	SubjectTenant  SubjectType = "tenant"
	SubjectService SubjectType = "service"
)

// SubjectRef identifies a principal or set of principals in a PolicyBinding.
type SubjectRef struct {
	TenantID ids.TenantID `json:"tenantId"`
	Type     SubjectType  `json:"type"` // user | group | role | tenant | service
	ID       string       `json:"id"`
}

// ResourceSelector matches one or more target nodes by exact key, externalId, or labels.
type ResourceSelector struct {
	NodeKey    ids.NodeKey       `json:"nodeKey,omitempty"`
	ExternalID ids.ExternalID    `json:"externalId,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
}

// ResourceDesc is the mesh-independent abstraction of a target resource (preserves R4:
// internal/control/grant never imports internal/control/mesh).
type ResourceDesc struct {
	NodeKey      ids.NodeKey       `json:"nodeKey"`
	ExternalID   ids.ExternalID    `json:"externalId,omitempty"`
	Kind         string            `json:"kind,omitempty"`
	Labels       map[string]string `json:"labels,omitempty"`
	Capabilities []string          `json:"capabilities,omitempty"` // protocol capabilities, e.g. dsh.v2, tcp
	Banned       bool              `json:"banned,omitempty"`
}

// Effect determines whether a matching binding allows or explicitly denies access.
type Effect string

const (
	EffectAllow Effect = "allow"
	EffectDeny  Effect = "deny"
)

// PolicySource identifies which tier produced a binding or decision.
type PolicySource string

const (
	SourceRevocation PolicySource = "revocation"
	SourcePush       PolicySource = "push"
	SourceJWT        PolicySource = "jwt"
	SourceLocal      PolicySource = "local"
	SourceOwner      PolicySource = "owner"
	SourceWebhook    PolicySource = "webhook"
)

// Grant (unified PolicyBinding) shares or restricts node access for a user,
// group, role, tenant, or service across exact node keys, external IDs, or labels.
type Grant struct {
	ID           string            `json:"id"`
	Resource     ids.NodeKey       `json:"resource"`
	Grantee      ids.Owner         `json:"grantee"`
	Subject      *SubjectRef       `json:"subject,omitempty"`
	Selector     *ResourceSelector `json:"selector,omitempty"`
	Preset       Preset            `json:"preset,omitempty"`
	Role         Role              `json:"role"`
	Capabilities []string          `json:"capabilities,omitempty"`
	Protocols    []string          `json:"protocols,omitempty"`
	Scopes       []string          `json:"scopes,omitempty"` // e.g. "sessions:<id>", "allowedRoots:/work"
	Effect       Effect            `json:"effect,omitempty"` // allow (default) | deny
	Source       PolicySource      `json:"source,omitempty"` // local (default) | push | jwt
	ExternalRef  string            `json:"externalRef,omitempty"`
	Revision     int64             `json:"revision,omitempty"`
	CreatedBy    ids.Owner         `json:"createdBy,omitempty"`
	ExpiresAt    time.Time         `json:"expiresAt"`
	CreatedAt    time.Time         `json:"createdAt"`
}

// PolicyBinding is the Stage 5 semantic alias for the unified Grant record.
type PolicyBinding = Grant

// TicketClaims are signed into a short-lived Ed25519 role ticket.
type TicketClaims struct {
	Node            ids.NodeKey `json:"node"`
	Subject         ids.Owner   `json:"subject"`
	Role            Role        `json:"role"`
	Preset          Preset      `json:"preset,omitempty"`
	GrantID         string      `json:"grantId,omitempty"`
	DecisionID      string      `json:"decisionId,omitempty"`
	AllowTerminal   bool        `json:"allowTerminal"`
	Capabilities    []string    `json:"capabilities,omitempty"`
	AllowedSessions []string    `json:"allowedSessions,omitempty"`
	AllowedPaths    []string    `json:"allowedPaths,omitempty"`
	ExpiresAt       time.Time   `json:"expiresAt"`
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

// BindingRepository extends Repository with tenant-wide listing, idempotent
// ExternalRef upsert/delete, and cascading resource deletion.
type BindingRepository interface {
	Repository
	ListAll(ctx context.Context) ([]Grant, error)
	GetByExternalRef(ctx context.Context, tenant ids.TenantID, externalRef string) (Grant, error)
	DeleteByExternalRef(ctx context.Context, tenant ids.TenantID, externalRef string) error
	DeleteByResource(ctx context.Context, res ids.NodeKey) (int, error)
}

// Service is the grant domain service.
type Service interface {
	Create(ctx context.Context, p auth.Principal, g Grant) (Grant, error)
	Revoke(ctx context.Context, p auth.Principal, id string) error
	List(ctx context.Context, p auth.Principal) ([]Grant, error)
	IssueTicket(ctx context.Context, p auth.Principal, node ids.NodeKey, sessionID string) (string, TicketClaims, error)
}
