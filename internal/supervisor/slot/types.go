package slot

import (
	"context"
	"io"
	"net"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

// State aliases the wire slot state.
type State = supervisorv1.SlotState

// AllowedTransitions is the frozen state machine (docs/architecture/08 §4.2).
// Any transition not listed here is a bug and MUST be rejected.
var AllowedTransitions = map[State][]State{
	supervisorv1.SlotFree:      {supervisorv1.SlotPreparing},
	supervisorv1.SlotPreparing: {supervisorv1.SlotStarting, supervisorv1.SlotFailed},
	supervisorv1.SlotStarting:  {supervisorv1.SlotReady, supervisorv1.SlotFailed},
	supervisorv1.SlotReady:     {supervisorv1.SlotBusy, supervisorv1.SlotDraining, supervisorv1.SlotRevoking},
	supervisorv1.SlotBusy:      {supervisorv1.SlotReady, supervisorv1.SlotDraining, supervisorv1.SlotRevoking},
	supervisorv1.SlotDraining:  {supervisorv1.SlotStopping, supervisorv1.SlotRevoking},
	supervisorv1.SlotStopping:  {supervisorv1.SlotFree},
	supervisorv1.SlotRevoking:  {supervisorv1.SlotFree},
	supervisorv1.SlotFailed:    {supervisorv1.SlotFree},
}

// Secrets are generated per slot start (32 bytes each, crypto/rand).
type Secrets struct {
	GatekeeperToken secret.Secret // data-plane bearer injected by proxy
	SupervisorToken secret.Secret // supervisor control-channel bearer
	InternalToken   secret.Secret // headless-control internal token
}

// Fd3Payload is the exact JSON written once to fd 3 and then closed.
// The writer obtains raw values through secret.Revealer only.
type Fd3Payload struct {
	V               int    `json:"v"` // = 1
	GatekeeperToken string `json:"gatekeeperToken"`
	SupervisorToken string `json:"supervisorToken"`
	InternalToken   string `json:"internalToken"`
	Socket          string `json:"socket"` // /run/harness/slot/gatekeeper.sock
}

// Slot is a read-only snapshot.
type Slot struct {
	Index          int
	SandboxID      string
	Generation     int64
	State          State
	Mode           supervisorv1.Mode
	Network        supervisorv1.NetworkMode
	Limits         supervisorv1.Limits
	LeaseEpoch     int64
	HostSocketPath string // host-side path of gatekeeper.sock
	PID            int
	StartedAt      time.Time
	LastActiveAt   time.Time
}

// Transition is emitted on every state change.
type Transition struct {
	SandboxID string
	Slot      int
	From, To  State
	Reason    string
	At        time.Time
}

// IdleSignals are the four zero-false-kill signals (docs/architecture/08 §4.5).
type IdleSignals struct {
	ActiveTurns     int
	ActiveTerminals int
	Draining        bool
	LiveWS          int
	InflightHTTP    int
	LastByteAt      time.Time
	CPUDelta        time.Duration // over the CPU window
}

// IdleJudge decides whether a slot may start draining. It MUST require all
// four signals idle twice, separated by the confirmation interval.
type IdleJudge interface {
	Observe(sandboxID string, s IdleSignals, now time.Time) (shouldDrain bool)
}

// SecretDeliverer writes Fd3Payload to the pipe write end and closes it.
type SecretDeliverer interface {
	Deliver(w io.WriteCloser, s Secrets, socket string) error
}

// ControlClient talks to the in-slot headless-control through the Gatekeeper
// UDS supervisor channel (/internal/control/*).
type ControlClient interface {
	RuntimeState(ctx context.Context) (supervisorv1.RuntimeSnapshot, error)
	Drain(ctx context.Context) error
	Forward(ctx context.Context, action supervisorv1.ControlAction, body []byte) ([]byte, error)
}

// Manager is the slot orchestration API used by api and proxy.
type Manager interface {
	Ensure(ctx context.Context, req supervisorv1.EnsureRequest) (Slot, error)
	Get(sandboxID string) (Slot, bool)
	List() []Slot
	Drain(ctx context.Context, sandboxID string, deadline time.Duration) error
	Revoke(ctx context.Context, sandboxID string) error
	Control(sandboxID string) (ControlClient, error)
	Capacity() supervisorv1.Capacity
	Transitions() <-chan Transition
	// Dialer returns a UDS dialer to the slot Gatekeeper (used by proxy).
	Dialer(sandboxID string) (func(ctx context.Context) (net.Conn, error), error)
	// GatekeeperToken returns the data-plane token of a running slot.
	GatekeeperToken(sandboxID string) (secret.Secret, error)
}
