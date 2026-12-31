package mesh

import (
	"context"
	"errors"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

// Errors.
var (
	ErrNotFound            = errors.New("mesh: node not found")
	ErrBadProof            = errors.New("mesh: challenge signature invalid or expired")
	ErrStaleBoot           = errors.New("mesh: stale boot generation") // maps to HTTP 409
	ErrScopeViolation      = errors.New("mesh: principal not allowed for node")
	ErrBanned              = errors.New("mesh: node is banned")
	ErrDeviceNetIDMismatch = errors.New("mesh: device_net_id does not match public_key")
)

// Kind is the node kind.
type Kind string

const (
	KindDesktop      Kind = "desktop"
	KindBYOServer    Kind = "byo_server"
	KindCloudSandbox Kind = "cloud_sandbox"
	KindAgentSandbox Kind = "agent_sandbox"
)

// Presence is the node presence.
type Presence string

const (
	PresenceOnline    Presence = "online"
	PresenceOffline   Presence = "offline"
	PresenceSuspended Presence = "suspended"
	PresenceWaking    Presence = "waking"
)

// SandboxIntent mirrors the business intent of a sandbox-kind node.
type SandboxIntent string

const (
	IntentActive  SandboxIntent = "Active"
	IntentStopped SandboxIntent = "Stopped"
	IntentRevoked SandboxIntent = "Revoked"
)

// SandboxRef links sandbox-kind nodes to their sandbox.
type SandboxRef struct {
	SandboxID ids.SandboxID
	Pool      string
	Intent    SandboxIntent
}

// Node is the unified MeshNode.
type Node struct {
	Key               ids.NodeKey
	ExternalID        ids.ExternalID
	DeviceNetID       ids.DeviceNetID
	PublicKey         []byte
	Kind              Kind
	DisplayName       string
	Hostname          string
	Capabilities      []string
	Labels            map[string]string
	Endpoints         []string
	AllowRemoteAccess bool
	Banned            bool
	Presence          Presence
	BootID            ids.BootID
	ConfigVersion     int64
	LastSeenAt        time.Time
	LeaseExpiresAt    time.Time
	SandboxRef        *SandboxRef
}

// Challenge is a one-time nonce.
type Challenge struct {
	Nonce     []byte
	ExpiresAt time.Time
}

// RegisterInput is the domain form of a registration.
type RegisterInput struct {
	NodeID       ids.NodeID
	ExternalID   ids.ExternalID
	DeviceNetID  ids.DeviceNetID
	PublicKey    []byte
	Nonce        []byte
	Signature    []byte
	BootID       ids.BootID
	Kind         Kind
	DisplayName  string
	Hostname     string
	Capabilities []string
	Labels       map[string]string
	Endpoints    []string
}

// ListFilter filters device listings.
type ListFilter struct {
	Kinds          []Kind
	IncludeShared  bool // include nodes shared via grants (user, group, label, JWT)
	IncludeRevoked bool // default false: omit IntentRevoked sandbox nodes
	ExternalID     ids.ExternalID
	Labels         map[string]string
	AllUsers       bool // admin/service: list all nodes within principal's tenant
}

// BatchQuery selects multiple nodes by NodeID and/or ExternalID.
type BatchQuery struct {
	NodeIDs     []ids.NodeID
	ExternalIDs []ids.ExternalID
	TenantID    ids.TenantID
}

// ProofVerifier verifies the nonce signature with the device public key.
type ProofVerifier interface {
	Verify(publicKey, nonce, signature []byte) error
}

// Repository persists nodes (adapter: persist/postgres, persist/memory).
type Repository interface {
	Get(ctx context.Context, key ids.NodeKey) (Node, error)
	Put(ctx context.Context, n Node) error
	List(ctx context.Context, owner ids.Owner, f ListFilter) ([]Node, error)
	Delete(ctx context.Context, key ids.NodeKey) error
	GetByExternalID(ctx context.Context, tenant ids.TenantID, extID ids.ExternalID) (Node, error)
	GetByDeviceNetID(ctx context.Context, dnID ids.DeviceNetID) (Node, error)
	ListByTenant(ctx context.Context, tenant ids.TenantID) ([]Node, error)
	BatchGet(ctx context.Context, tenant ids.TenantID, owner *ids.Owner, q BatchQuery) ([]Node, error)
}

// PresenceStore keeps online TTL leases (adapter: persist/redis).
type PresenceStore interface {
	Touch(ctx context.Context, key ids.NodeKey, boot ids.BootID, ttl time.Duration) error
	Set(ctx context.Context, key ids.NodeKey, p Presence) error
	Get(ctx context.Context, key ids.NodeKey) (Presence, ids.BootID, error)
}

// Registry is the mesh domain service.
type Registry interface {
	Challenge(ctx context.Context, p auth.Principal, node ids.NodeID) (Challenge, error)
	Register(ctx context.Context, p auth.Principal, in RegisterInput) (Node, error)
	UpdateEndpoints(ctx context.Context, p auth.Principal, node ids.NodeID, boot ids.BootID, endpoints []string) error
	Ready(ctx context.Context, p auth.Principal, node ids.NodeID, boot ids.BootID) error
	Heartbeat(ctx context.Context, p auth.Principal, node ids.NodeID, boot ids.BootID) (next time.Duration, err error)
	Close(ctx context.Context, p auth.Principal, node ids.NodeID, boot ids.BootID) error
	Get(ctx context.Context, key ids.NodeKey) (Node, error)
	GetByExternalID(ctx context.Context, p auth.Principal, extID ids.ExternalID) (Node, error)
	GetByDeviceNetID(ctx context.Context, dnID ids.DeviceNetID) (Node, error)
	BatchGet(ctx context.Context, p auth.Principal, q BatchQuery) ([]Node, error)
	List(ctx context.Context, p auth.Principal, f ListFilter) ([]Node, error)
	Update(ctx context.Context, p auth.Principal, node ids.NodeID, allowRemote *bool, displayName *string) (Node, error)
	Delete(ctx context.Context, p auth.Principal, key ids.NodeKey) error
	SetBanned(ctx context.Context, p auth.Principal, key ids.NodeKey, banned bool) (Node, error)
	SetPresence(ctx context.Context, key ids.NodeKey, presence Presence) error
	// ReadyEvents notifies (e.g. wake) when a node becomes ready with a new boot id.
	ReadyEvents() <-chan ReadyEvent
}

// LegacyReporter isolates deprecated `/terminal/report/register` and `/terminal/report/close`
// compatibility paths from core mesh registration logic.
type LegacyReporter interface {
	ReportRegister(ctx context.Context, p auth.Principal, bootID ids.BootID, hostname string) (Node, time.Duration, error)
	CloseByBoot(ctx context.Context, p auth.Principal, boot ids.BootID) error
}

// ReadyEvent is emitted after Ready.
type ReadyEvent struct {
	Key    ids.NodeKey
	BootID ids.BootID
	At     time.Time
}
