package slot

import (
	"context"
	"io"
	"net"
	"time"

	southboundv1 "github.com/FusionSync/fusion-control/pkg/southbound/v1"
	"github.com/FusionSync/fusion-supervisor/internal/pkg/secret"
	profilesv1 "github.com/FusionSync/fusion-supervisor/profiles/v1"
)

// State aliases the wire slot state.
type State = southboundv1.SlotState

// AllowedTransitions is the frozen slot state machine.
// Any transition not listed here is a bug and MUST be rejected.
var AllowedTransitions = map[State][]State{
	southboundv1.SlotFree:      {southboundv1.SlotPreparing},
	southboundv1.SlotPreparing: {southboundv1.SlotStarting, southboundv1.SlotFailed},
	southboundv1.SlotStarting:  {southboundv1.SlotReady, southboundv1.SlotFailed},
	southboundv1.SlotReady:     {southboundv1.SlotBusy, southboundv1.SlotDraining, southboundv1.SlotRevoking},
	southboundv1.SlotBusy:      {southboundv1.SlotReady, southboundv1.SlotDraining, southboundv1.SlotRevoking},
	southboundv1.SlotDraining:  {southboundv1.SlotStopping, southboundv1.SlotRevoking},
	southboundv1.SlotStopping:  {southboundv1.SlotFree},
	southboundv1.SlotRevoking:  {southboundv1.SlotFree},
	southboundv1.SlotFailed:    {southboundv1.SlotFree},
}

// Secrets are generated per slot start (32 bytes each, crypto/rand).
type Secrets struct {
	GatekeeperToken secret.Secret // data-plane ingress bearer token (secret name: ingressToken)
	SupervisorToken secret.Secret // supervisor control-channel bearer (secret name: supervisorToken)
	InternalToken   secret.Secret // optional internal service token (secret name: internalToken)
}

// Fd3Payload represents the standard v1 JSON shape written once to fd 3.
type Fd3Payload struct {
	V               int    `json:"v"` // = 1
	GatekeeperToken string `json:"gatekeeperToken,omitempty"`
	SupervisorToken string `json:"supervisorToken,omitempty"`
	InternalToken   string `json:"internalToken,omitempty"`
	Socket          string `json:"socket,omitempty"`
	Port            int    `json:"port,omitempty"`
}

// ProxyTarget describes how the northbound proxy connects to and authenticates with a running slot.
type ProxyTarget struct {
	Dialer           func(ctx context.Context) (net.Conn, error)
	Auth             string        // profilesv1.IngressAuthNone | profilesv1.IngressAuthBearer
	Token            secret.Secret // non-zero when Auth == bearer
	InjectRoleHeader bool
	Mode             southboundv1.Mode
}

// Slot is a read-only snapshot.
type Slot struct {
	Index          int
	SandboxID      string
	Profile        string
	Generation     int64
	State          State
	Mode           southboundv1.Mode
	Network        southboundv1.NetworkMode
	Limits         southboundv1.Limits
	LeaseEpoch     int64
	IngressType    string
	IngressAddr    string
	HostSocketPath string // host-side path of unix socket when IngressType == unix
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

// IdleSignals are the four zero-false-kill signals.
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

// SecretDeliverer writes profile-configured JSON secrets to the fd 3 pipe write end and closes it.
type SecretDeliverer interface {
	Deliver(w io.WriteCloser, spec profilesv1.Fd3Spec, s Secrets, socket string, port int) error
}

// ControlClient talks to an optional in-slot control service over the slot's
// ingress transport (e.g. /internal/control/*).
type ControlClient interface {
	RuntimeState(ctx context.Context) (southboundv1.RuntimeSnapshot, error)
	Drain(ctx context.Context) error
	Forward(ctx context.Context, action southboundv1.ControlAction, body []byte) ([]byte, error)
}

// Manager is the slot orchestration API used by api and proxy.
type Manager interface {
	Ensure(ctx context.Context, req southboundv1.EnsureRequest) (Slot, error)
	Get(sandboxID string) (Slot, bool)
	List() []Slot
	Drain(ctx context.Context, sandboxID string, deadline time.Duration) error
	Revoke(ctx context.Context, sandboxID string) error
	Control(sandboxID string) (ControlClient, error)
	Capacity() southboundv1.Capacity
	Transitions() <-chan Transition
	// Dialer returns a dialer to the slot ingress endpoint (unix or tcp).
	Dialer(sandboxID string) (func(ctx context.Context) (net.Conn, error), error)
	// GatekeeperToken returns the data-plane token of a running slot (zero if ingress auth is none).
	GatekeeperToken(sandboxID string) (secret.Secret, error)
}
