package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/lease"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

// Errors.
var (
	ErrNoCapacity = errors.New("scheduler: no capacity")
	ErrNotFound   = errors.New("scheduler: sandbox not found")
	ErrRevoked    = errors.New("scheduler: sandbox intent is Revoked")
)

// Desired is the business intent.
type Desired string

const (
	DesiredActive  Desired = "Active"
	DesiredStopped Desired = "Stopped"
	DesiredRevoked Desired = "Revoked"
)

// BackendKind identifies a RuntimeBackend.
type BackendKind string

const (
	BackendSharedPool   BackendKind = "shared"
	BackendAgentSandbox BackendKind = "agent-sandbox"
)

// Intent is the desired state (PostgreSQL, via persist).
type Intent struct {
	SandboxID     ids.SandboxID
	ExternalID    ids.ExternalID
	NodeID        ids.NodeID
	Owner         ids.Owner
	Mode          supervisorv1.Mode
	Desired       Desired
	Backend       BackendKind
	Limits        supervisorv1.Limits
	Network       supervisorv1.NetworkMode
	Idle          supervisorv1.IdlePolicy
	PluginContext json.RawMessage
	Labels        map[string]string
	Mounts        []supervisorv1.Mount
	Generation    int64
	UpdatedAt     time.Time
}

// Placement records where a sandbox runs.
type Placement struct {
	SandboxID ids.SandboxID
	Pod       ids.PodName
	Slot      ids.SlotIndex
	Epoch     lease.Epoch
	ProxyBase string
}

// Observed is the merged runtime state.
type Observed struct {
	SandboxID  ids.SandboxID
	State      supervisorv1.SlotState
	Placement  *Placement
	LastSeenAt time.Time
}

// PodCapacity is one supervisor's capacity sample.
type PodCapacity struct {
	Pod       ids.PodName
	BaseURL   string
	Capacity  supervisorv1.Capacity
	SampledAt time.Time
}

// Packer chooses a Pod (bin-packing: fill the fullest Pod that still fits; never a draining Pod).
type Packer interface {
	Place(in Intent, pods []PodCapacity) (ids.PodName, error)
}

// RuntimeBackend drives one backend kind.
type RuntimeBackend interface {
	Kind() BackendKind
	Ensure(ctx context.Context, in Intent, l lease.Lease) (Placement, error)
	Drain(ctx context.Context, p Placement, deadline time.Duration) error
	Revoke(ctx context.Context, p Placement) error
	Status(ctx context.Context, p Placement) (supervisorv1.SandboxStatus, error)
	Capacities(ctx context.Context) ([]PodCapacity, error)
}

// SupervisorClientFactory returns a supervisorv1.Client for a Pod.
type SupervisorClientFactory interface {
	For(pod ids.PodName, baseURL string) supervisorv1.Client
}

// IntentRepository persists intents and placements.
type IntentRepository interface {
	PutIntent(ctx context.Context, in Intent) (Intent, error)
	GetIntent(ctx context.Context, id ids.SandboxID) (Intent, error)
	ListIntents(ctx context.Context, owner *ids.Owner, cursor string, limit int) ([]Intent, string, error)
	PutPlacement(ctx context.Context, p Placement) error
	GetPlacement(ctx context.Context, id ids.SandboxID) (Placement, bool, error)
	DeletePlacement(ctx context.Context, id ids.SandboxID) error
}

// Scheduler is the sandbox domain service.
type Scheduler interface {
	Upsert(ctx context.Context, in Intent) (Intent, error)
	Ensure(ctx context.Context, id ids.SandboxID) (Placement, error)
	Suspend(ctx context.Context, id ids.SandboxID) error
	Stop(ctx context.Context, id ids.SandboxID) error
	Revoke(ctx context.Context, id ids.SandboxID) error
	Status(ctx context.Context, id ids.SandboxID) (Observed, error)
	Snapshot(ctx context.Context) ([]PodCapacity, error)
}
