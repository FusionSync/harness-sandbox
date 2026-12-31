package supervisorv1

import (
	"encoding/json"
	"time"
)

// APIVersion is the path version segment of this contract.
const APIVersion = "v1"

// Routes served by harness-supervisor. "{id}" is the SandboxID.
const (
	RouteSandboxes    = "/v1/sandboxes"                       // POST ensure
	RouteSandbox      = "/v1/sandboxes/{id}"                  // GET status, DELETE ?force=true revoke
	RouteSandboxDrain = "/v1/sandboxes/{id}/drain"            // POST
	RouteSandboxProxy = "/v1/sandboxes/{id}/proxy/"           // ANY, HTTP streaming + WS upgrade
	RouteSandboxCtrl  = "/v1/sandboxes/{id}/control/{action}" // POST, action ∈ ControlAction
	RouteCapacity     = "/v1/capacity"                        // GET
	RouteMetrics      = "/v1/metrics"                         // GET Prometheus text format
	RouteHealthz      = "/healthz"                            // GET liveness
	RouteReadyz       = "/readyz"                             // GET readiness (503 while draining / probe unmet)
)

// Mode is the neutral runtime mode of a sandbox slot. Mode patches are
// provided by the overlay (cordis.mode.<mode>.yml); the supervisor only selects them.
type Mode string

const (
	ModeCloudHost       Mode = "cloud_host"       // personal cloud host, Owner role
	ModeAutonomousAgent Mode = "autonomous_agent" // platform-managed agent, App-Locked role
	ModeStandalonePair  Mode = "standalone_pair"  // self-hosted single instance (no supervisor); listed for completeness
)

// IsolationLevel is the detected security baseline (docs/architecture/08 §1.7).
type IsolationLevel string

const (
	IsolationL0     IsolationLevel = "L0"  // hostUsers:false + procMount Unmasked
	IsolationL1     IsolationLevel = "L1"  // privileged container, non-root uid 1000
	IsolationL1Plus IsolationLevel = "L1+" // L1 + cgroup delegation then setresuid(1000)
	IsolationL2     IsolationLevel = "L2"  // one slot per Pod (agent-sandbox / gVisor / Kata)
	IsolationL3     IsolationLevel = "L3"  // emergency Landlock fallback, dev only
)

// SlotState is a state of the slot state machine (docs/architecture/08 §4.2).
type SlotState string

const (
	SlotFree      SlotState = "Free"
	SlotPreparing SlotState = "Preparing"
	SlotStarting  SlotState = "Starting"
	SlotReady     SlotState = "Ready"
	SlotBusy      SlotState = "Busy"
	SlotDraining  SlotState = "Draining"
	SlotStopping  SlotState = "Stopping"
	SlotRevoking  SlotState = "Revoking"
	SlotFailed    SlotState = "Failed"
)

// NetworkMode selects shared Pod netns or a per-slot netns via pasta.
type NetworkMode string

const (
	NetworkShared   NetworkMode = "shared"
	NetworkIsolated NetworkMode = "isolated"
)

// MountKind is the logical role of a storage mount.
type MountKind string

const (
	MountDSHHome   MountKind = "dsh-home"  // -> /home/sandbox/.dsh
	MountWorkspace MountKind = "workspace" // -> /home/sandbox/workspace
	MountShared    MountKind = "shared"    // -> Target (e.g. /home/sandbox/clouddrive)
)

// ControlAction is a whitelisted action forwarded to the slot's supervisor control channel.
type ControlAction string

const (
	ControlAuth      ControlAction = "auth"      // hot credential injection
	ControlBootstrap ControlAction = "bootstrap" // session bootstrap
)

// Mount describes one storage mount. Source MUST resolve under the configured
// storage root (path traversal is rejected with ErrorCodeInvalidMount).
type Mount struct {
	Kind     MountKind `json:"kind"`
	Source   string    `json:"source"`
	Target   string    `json:"target,omitempty"`
	ReadOnly bool      `json:"readOnly,omitempty"`
}

// Limits are per-slot resource limits. Enforcement depends on the resource tier (R1/R2).
type Limits struct {
	MemoryMiB int `json:"memoryMiB,omitempty"`
	CPUMilli  int `json:"cpuMilli,omitempty"`
	Pids      int `json:"pids,omitempty"`
	TmpMiB    int `json:"tmpMiB,omitempty"`
	HeapMiB   int `json:"heapMiB,omitempty"`
}

// Lease carries the control-plane single-writer lease used for fencing.
// The supervisor rejects an ensure whose Epoch is lower than the epoch
// recorded in the storage lock file (.harness-lock.json).
type Lease struct {
	Epoch     int64     `json:"epoch"`
	Holder    string    `json:"holder"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// IdlePolicy configures zero-false-kill idle suspension.
type IdlePolicy struct {
	SuspendAfterSeconds int `json:"suspendAfterSeconds,omitempty"`
}

// AuthInjection is delivered to the in-slot headless-control plugin via the
// supervisor control channel. Memory only; never logged or persisted.
type AuthInjection struct {
	ControlPlaneURL string          `json:"controlPlaneUrl,omitempty"`
	AccessToken     string          `json:"accessToken,omitempty"`
	TenantID        string          `json:"tenantId,omitempty"`
	Principal       json.RawMessage `json:"principal,omitempty"`
}

// EnsureRequest is the body of POST /v1/sandboxes.
type EnsureRequest struct {
	SandboxID     string          `json:"sandboxId"`
	Generation    int64           `json:"generation"`
	Mode          Mode            `json:"mode"`
	Auth          *AuthInjection  `json:"auth,omitempty"`
	PluginContext json.RawMessage `json:"pluginContext,omitempty"` // opaque, passed through untouched
	Mounts        []Mount         `json:"mounts"`
	Limits        Limits          `json:"limits"`
	Network       NetworkMode     `json:"network,omitempty"`
	Lease         Lease           `json:"lease"`
	Idle          IdlePolicy      `json:"idle,omitempty"`
}

// EnsureResponse is returned by POST /v1/sandboxes.
type EnsureResponse struct {
	SandboxID      string         `json:"sandboxId"`
	Slot           int            `json:"slot"`
	State          SlotState      `json:"state"`
	IsolationLevel IsolationLevel `json:"isolationLevel"`
	ProxyBase      string         `json:"proxyBase"`
}

// Usage is a point-in-time resource usage sample of one slot.
type Usage struct {
	MemoryBytes int64   `json:"memoryBytes"`
	Pids        int     `json:"pids"`
	CPUSeconds  float64 `json:"cpuSeconds"`
}

// RuntimeSnapshot mirrors the in-slot headless-control runtime-state.
type RuntimeSnapshot struct {
	ActiveTurns     int  `json:"activeTurns"`
	ActiveTerminals int  `json:"activeTerminals"`
	Draining        bool `json:"draining"`
	LiveStreams     int  `json:"liveStreams"`
}

// SandboxStatus is returned by GET /v1/sandboxes/{id}.
type SandboxStatus struct {
	SandboxID      string          `json:"sandboxId"`
	Generation     int64           `json:"generation"`
	Slot           int             `json:"slot"`
	State          SlotState       `json:"state"`
	Mode           Mode            `json:"mode"`
	Network        NetworkMode     `json:"network"`
	IsolationLevel IsolationLevel  `json:"isolationLevel"`
	LeaseEpoch     int64           `json:"leaseEpoch"`
	StartedAt      time.Time       `json:"startedAt"`
	LastActiveAt   time.Time       `json:"lastActiveAt"`
	Usage          Usage           `json:"usage"`
	Runtime        RuntimeSnapshot `json:"runtime"`
}

// DrainRequest is the body of POST /v1/sandboxes/{id}/drain.
type DrainRequest struct {
	DeadlineSeconds int `json:"deadlineSeconds,omitempty"`
}

// Capacity is returned by GET /v1/capacity and drives autoscaling.
type Capacity struct {
	SlotsTotal           int            `json:"slotsTotal"`
	SlotsUsed            int            `json:"slotsUsed"`
	SlotsWarm            int            `json:"slotsWarm"`
	ActiveTurns          int            `json:"activeTurns"`
	Draining             bool           `json:"draining"`
	IsolationLevel       IsolationLevel `json:"isolationLevel"`
	MemoryAvailableBytes int64          `json:"memoryAvailableBytes"`
}

// ErrorCode is a machine-readable error code.
type ErrorCode string

const (
	ErrorCodeUnauthenticated ErrorCode = "unauthenticated"
	ErrorCodeNotFound        ErrorCode = "not_found"
	ErrorCodeConflict        ErrorCode = "conflict"    // generation mismatch
	ErrorCodeStaleEpoch      ErrorCode = "stale_epoch" // fencing rejected
	ErrorCodeNoCapacity      ErrorCode = "no_capacity"
	ErrorCodeInvalidMount    ErrorCode = "invalid_mount"
	ErrorCodeModeRejected    ErrorCode = "mode_rejected" // isolation insufficient for mode
	ErrorCodeDraining        ErrorCode = "draining"
	ErrorCodeInternal        ErrorCode = "internal"
)

// Error is the JSON error body of every non-2xx response.
type Error struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
}
