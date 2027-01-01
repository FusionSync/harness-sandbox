package resources

import (
	"context"
	"time"

	southboundv1 "github.com/FusionSync/harness-control/pkg/southbound/v1"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/probe"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/procs"
)

// Usage is a resource sample of one slot.
type Usage struct {
	MemoryBytes int64 // PSS sum (R2) or memory.current (R1)
	Pids        int
	CPU         time.Duration // cumulative CPU time of the slot tree
	SampledAt   time.Time
}

// BreachKind identifies which limit was exceeded.
type BreachKind string

const (
	BreachMemory BreachKind = "memory"
	BreachPids   BreachKind = "pids"
	BreachCPU    BreachKind = "cpu"
)

// Breach is emitted by the watchdog; the slot manager drains first, then kills.
type Breach struct {
	Slot  int
	Kind  BreachKind
	Usage Usage
	Limit southboundv1.Limits
}

// Controller applies and samples limits for one tier.
type Controller interface {
	Tier() probe.ResourceTier
	Apply(ctx context.Context, slot int, g procs.Group, l southboundv1.Limits) error
	Usage(ctx context.Context, slot int) (Usage, error)
	Release(ctx context.Context, slot int) error
	// Breaches streams limit violations (R2 watchdog; R1 reports memory.events oom).
	Breaches() <-chan Breach
}
