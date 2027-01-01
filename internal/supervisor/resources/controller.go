package resources

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	southboundv1 "github.com/FusionSync/harness-control/pkg/southbound/v1"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/probe"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/procs"
)

type trackedSlot struct {
	group      procs.Group
	limits     southboundv1.Limits
	cgroupPath string
	breached   map[BreachKind]bool
}

// Manager implements Controller across R1 (cgroup v2 delegation), R2 (user-space watchdog),
// and R3 (fallback). Never uses per-slot RLIMIT_NPROC or RLIMIT_AS.
type Manager struct {
	tier       probe.ResourceTier
	cgroupRoot string
	procRoot   string
	pollEvery  time.Duration
	clk        clock.Clock

	mu       sync.Mutex
	slots    map[int]*trackedSlot
	breaches chan Breach
}

// Option customizes a resources.Manager.
type Option func(*Manager)

// WithCgroupRoot overrides the cgroup v2 root directory (default "/sys/fs/cgroup").
func WithCgroupRoot(root string) Option {
	return func(m *Manager) { m.cgroupRoot = root }
}

// WithProcRoot overrides /proc root for tests.
func WithProcRoot(root string) Option {
	return func(m *Manager) { m.procRoot = root }
}

// WithPollInterval sets the watchdog sampling interval (default 200ms).
func WithPollInterval(d time.Duration) Option {
	return func(m *Manager) {
		if d > 0 {
			m.pollEvery = d
		}
	}
}

// WithClock injects a clock.Clock.
func WithClock(clk clock.Clock) Option {
	return func(m *Manager) {
		if clk != nil {
			m.clk = clk
		}
	}
}

// NewManager creates a resource Controller for the given tier.
func NewManager(tier probe.ResourceTier, opts ...Option) *Manager {
	m := &Manager{
		tier:       tier,
		cgroupRoot: "/sys/fs/cgroup",
		procRoot:   "/proc",
		pollEvery:  200 * time.Millisecond,
		clk:        clock.Real(),
		slots:      make(map[int]*trackedSlot),
		breaches:   make(chan Breach, 64),
	}
	for _, opt := range opts {
		opt(m)
	}
	return m
}

// Tier returns the active enforcement tier.
func (m *Manager) Tier() probe.ResourceTier { return m.tier }

// Breaches returns the channel of detected resource limit violations.
func (m *Manager) Breaches() <-chan Breach { return m.breaches }

// Apply attaches resource limits / tracking to a slot process group.
func (m *Manager) Apply(ctx context.Context, slot int, g procs.Group, l southboundv1.Limits) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	ts := &trackedSlot{
		group:    g,
		limits:   l,
		breached: make(map[BreachKind]bool),
	}

	if m.tier == probe.TierR1 {
		cgDir := filepath.Join(m.cgroupRoot, fmt.Sprintf("harness-slot-%d", slot))
		if err := applyCgroupV2(cgDir, g.PID, l); err != nil {
			return fmt.Errorf("resources: apply cgroup v2 for slot %d: %w", slot, err)
		}
		ts.cgroupPath = cgDir
		ts.group.CgroupPath = cgDir
	}

	m.mu.Lock()
	m.slots[slot] = ts
	m.mu.Unlock()
	return nil
}

// Usage samples current memory, pids, and CPU usage of a tracked slot.
func (m *Manager) Usage(ctx context.Context, slot int) (Usage, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return Usage{}, err
		}
	}
	m.mu.Lock()
	ts, ok := m.slots[slot]
	if !ok {
		m.mu.Unlock()
		return Usage{}, fmt.Errorf("resources: slot %d not tracked", slot)
	}
	g := ts.group
	cgPath := ts.cgroupPath
	m.mu.Unlock()

	now := m.clk.Now()
	if m.tier == probe.TierR1 && cgPath != "" {
		if u, err := sampleCgroupV2(cgPath, now); err == nil {
			return u, nil
		}
	}
	return SampleProcessTree(m.procRoot, g.PID, g.PGID, now)
}

// Release removes tracking and cleans up any slot cgroup directory.
func (m *Manager) Release(ctx context.Context, slot int) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	m.mu.Lock()
	ts, ok := m.slots[slot]
	delete(m.slots, slot)
	m.mu.Unlock()
	if !ok {
		return nil
	}
	if ts.cgroupPath != "" {
		_ = os.WriteFile(filepath.Join(ts.cgroupPath, "cgroup.kill"), []byte("1"), 0o644)
		if err := os.Remove(ts.cgroupPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// RunWatchdog periodically checks all tracked slots and emits Breach events on violation.
func (m *Manager) RunWatchdog(ctx context.Context) error {
	tk := m.clk.NewTicker(m.pollEvery)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tk.C():
			m.ScanOnce(ctx)
		}
	}
}

// ScanOnce runs one synchronous watchdog pass over all tracked slots.
func (m *Manager) ScanOnce(ctx context.Context) {
	m.mu.Lock()
	type snap struct {
		slot int
		ts   *trackedSlot
	}
	list := make([]snap, 0, len(m.slots))
	for id, ts := range m.slots {
		list = append(list, snap{slot: id, ts: ts})
	}
	m.mu.Unlock()

	for _, item := range list {
		u, err := m.Usage(ctx, item.slot)
		if err != nil {
			continue
		}
		m.checkBreach(item.slot, item.ts, u)
	}
}

func (m *Manager) checkBreach(slot int, ts *trackedSlot, u Usage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur, ok := m.slots[slot]; !ok || cur != ts {
		return
	}
	l := ts.limits
	if l.MemoryMiB > 0 {
		maxBytes := int64(l.MemoryMiB) * 1024 * 1024
		if u.MemoryBytes > maxBytes && !ts.breached[BreachMemory] {
			ts.breached[BreachMemory] = true
			m.emitBreach(Breach{Slot: slot, Kind: BreachMemory, Usage: u, Limit: l})
		}
	}
	if l.Pids > 0 {
		if u.Pids > l.Pids && !ts.breached[BreachPids] {
			ts.breached[BreachPids] = true
			m.emitBreach(Breach{Slot: slot, Kind: BreachPids, Usage: u, Limit: l})
		}
	}
}

func (m *Manager) emitBreach(b Breach) {
	select {
	case m.breaches <- b:
	default:
	}
}

func applyCgroupV2(cgDir string, pid int, l southboundv1.Limits) error {
	if err := os.MkdirAll(cgDir, 0o755); err != nil {
		return err
	}
	if l.MemoryMiB > 0 {
		maxBytes := int64(l.MemoryMiB) * 1024 * 1024
		highBytes := maxBytes * 9 / 10
		_ = os.WriteFile(filepath.Join(cgDir, "memory.max"), []byte(strconv.FormatInt(maxBytes, 10)), 0o644)
		_ = os.WriteFile(filepath.Join(cgDir, "memory.high"), []byte(strconv.FormatInt(highBytes, 10)), 0o644)
	}
	if l.Pids > 0 {
		_ = os.WriteFile(filepath.Join(cgDir, "pids.max"), []byte(strconv.Itoa(l.Pids)), 0o644)
	}
	if l.CPUMilli > 0 {
		quota := l.CPUMilli * 100 // period 100000us
		_ = os.WriteFile(filepath.Join(cgDir, "cpu.max"), []byte(fmt.Sprintf("%d 100000", quota)), 0o644)
	}
	if pid > 0 {
		if err := os.WriteFile(filepath.Join(cgDir, "cgroup.procs"), []byte(strconv.Itoa(pid)), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func sampleCgroupV2(cgDir string, now time.Time) (Usage, error) {
	memRaw, err := os.ReadFile(filepath.Join(cgDir, "memory.current"))
	if err != nil {
		return Usage{}, err
	}
	memBytes, err := strconv.ParseInt(strings.TrimSpace(string(memRaw)), 10, 64)
	if err != nil {
		return Usage{}, err
	}

	var pids int
	if pidsRaw, err := os.ReadFile(filepath.Join(cgDir, "pids.current")); err == nil {
		pids, _ = strconv.Atoi(strings.TrimSpace(string(pidsRaw)))
	}

	var cpuDur time.Duration
	if cpuRaw, err := os.ReadFile(filepath.Join(cgDir, "cpu.stat")); err == nil {
		for _, line := range strings.Split(string(cpuRaw), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 2 && fields[0] == "usage_usec" {
				if usec, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
					cpuDur = time.Duration(usec) * time.Microsecond
				}
			}
		}
	}

	return Usage{
		MemoryBytes: memBytes,
		Pids:        pids,
		CPU:         cpuDur,
		SampledAt:   now,
	}, nil
}
