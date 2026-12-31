package wake

import (
	"context"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

// Defaults (frozen targets).
const (
	DefaultHoldTTL    = 30 * time.Second
	DefaultRetryAfter = 1500 * time.Millisecond
)

// Failure reason codes sent to the initiator in a close event.
const (
	ReasonWakeTimeout     = "wake_timeout"
	ReasonNoCapacity      = "no_capacity"
	ReasonIntentNotActive = "intent_not_active"
	ReasonEnsureFailed    = "ensure_failed"
)

// Pending is one held envelope.
type Pending struct {
	Env       signal.Envelope
	HeldAt    time.Time
	ExpiresAt time.Time
	PrevBoot  ids.BootID // boot id at hold time; flush requires a different one
}

// PendingStore holds envelopes across replicas (adapter: persist/redis).
type PendingStore interface {
	Hold(ctx context.Context, target ids.NodeKey, p Pending) error
	Take(ctx context.Context, target ids.NodeKey) ([]Pending, error)
	Expired(ctx context.Context, now time.Time) ([]Pending, error)
}

// Coordinator is installed via signal.Router.SetInterceptor and consumes mesh.ReadyEvent.
type Coordinator interface {
	signal.Interceptor
	OnReady(ctx context.Context, ev mesh.ReadyEvent) error
	// Run processes ready events and expirations until ctx is done.
	Run(ctx context.Context) error
}
