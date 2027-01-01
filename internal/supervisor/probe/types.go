package probe

import (
	"context"

	southboundv1 "github.com/FusionSync/harness-control/pkg/southbound/v1"
)

// ResourceTier is the per-slot resource enforcement tier (docs/architecture/08 §4.6).
type ResourceTier string

const (
	TierR1 ResourceTier = "R1" // cgroup v2 delegation: memory.max/high, cpu.max, pids.max
	TierR2 ResourceTier = "R2" // user-space watchdog (PSS, pids, CPU)
	TierR3 ResourceTier = "R3" // fallback; never per-slot RLIMIT_NPROC / RLIMIT_AS
)

// Capabilities are raw probe results.
type Capabilities struct {
	UserNS         bool
	FreshProc      bool
	NestedBwrap    bool
	CgroupWritable bool
	LandlockABI    int // 0 = unavailable
	Pasta          bool
	BwrapVersion   string
	KernelRelease  string
}

// Result is the derived detection outcome.
type Result struct {
	Caps           Capabilities
	Level          southboundv1.IsolationLevel
	Tier           ResourceTier
	AllowedModes   []southboundv1.Mode
	NetnsAvailable bool
	// Reasons explains every unmet requirement (exposed by /readyz on 503).
	Reasons []string
}

// Prober runs all probes once at startup.
type Prober interface {
	Probe(ctx context.Context) (Result, error)
}
