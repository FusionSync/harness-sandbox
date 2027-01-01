package slot

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	southboundv1 "github.com/FusionSync/harness-control/pkg/southbound/v1"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	pkgmetrics "github.com/harness-sandbox/harness-sandbox/internal/pkg/metrics"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/config"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/logredact"
	supmetrics "github.com/harness-sandbox/harness-sandbox/internal/supervisor/metrics"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/probe"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/procs"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/resources"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/sandbox"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/storage"
)

// ProxyStatsFunc is an optional callback wired by cmd/harness-supervisor so
// the idle judge can read liveWS / inflightHTTP / lastByteAt without slot importing proxy.
type ProxyStatsFunc func(sandboxID string) (inflightHTTP int, liveWS int, lastByteAt time.Time)

// RevokeHook is called at t0 during Revoke/Drain to close live proxy connections.
type RevokeHook func(sandboxID string) int

// Deps bundles all L1/L2 collaborators of the slot Manager.
type Deps struct {
	Config    config.Config
	Probe     probe.Result
	Storage   storage.Resolver
	Locker    storage.DirLocker
	Builder   sandbox.ArgvBuilder
	Netns     sandbox.NetnsProvider
	Spawner   procs.Spawner
	Reaper    procs.Reaper
	Killer    procs.Killer
	Resources resources.Controller
	Redactor  logredact.Redactor
	Secrets   secret.Generator
	Revealer  secret.Revealer
	Deliverer SecretDeliverer
	IdleJudge IdleJudge
	Clock     clock.Clock
	Metrics   pkgmetrics.Registry
	Logger    *slog.Logger

	// Optional test/runtime hooks.
	ControlFactory func(socketPath string, supervisorToken secret.Secret) ControlClient
	LogOutput      io.Writer
	IdleCheckEvery time.Duration
	CPUIdleMax     time.Duration
}

type slotEntry struct {
	index          int
	sandboxID      string
	generation     int64
	state          State
	mode           southboundv1.Mode
	network        southboundv1.NetworkMode
	limits         southboundv1.Limits
	leaseEpoch     int64
	leaseHolder    string
	lockDir        string
	hostRunDir     string
	hostSocketPath string
	group          procs.Group
	secrets        Secrets
	ctrl           ControlClient
	netnsCloser    io.Closer
	startedAt      time.Time
	lastActiveAt   time.Time
	lastRuntime    southboundv1.RuntimeSnapshot
	lastCPU        time.Duration
	hasLastCPU     bool

	readyCh  chan struct{}
	startErr error
	freedCh  chan struct{}
}

// SlotManager implements Manager and orchestrates all slots in a supervisor Pod.
type SlotManager struct {
	deps Deps

	mu          sync.Mutex
	slots       []*slotEntry // indexed by 0..SlotsMax-1
	bySandbox   map[string]*slotEntry
	transitions chan Transition

	podDraining atomic.Bool
	onRevoke    atomic.Pointer[RevokeHook]
	proxyStats  atomic.Pointer[ProxyStatsFunc]

	// Registered metrics handles.
	mSlotsTotal      pkgmetrics.Gauge
	mSlotsUsed       pkgmetrics.Gauge
	mSlotsWarm       pkgmetrics.Gauge
	mSlotState       pkgmetrics.Gauge
	mActiveTurns     pkgmetrics.Gauge
	mSlotMemory      pkgmetrics.Gauge
	mSlotPids        pkgmetrics.Gauge
	mSlotCPU         pkgmetrics.Gauge
	mIsolationLevel  pkgmetrics.Gauge
	mStartDuration   pkgmetrics.Histogram
	mRevokeDuration  pkgmetrics.Histogram
	mPodDeletionCost pkgmetrics.Gauge
}

// NewManager creates a SlotManager with the given dependencies.
func NewManager(deps Deps) *SlotManager {
	if deps.Clock == nil {
		deps.Clock = clock.Real()
	}
	if deps.Secrets == nil {
		deps.Secrets = secret.NewGenerator()
	}
	if deps.Revealer == nil {
		deps.Revealer = secret.NewRevealer()
	}
	if deps.Deliverer == nil {
		deps.Deliverer = NewSecretDeliverer(deps.Revealer)
	}
	if deps.Redactor == nil {
		deps.Redactor = logredact.NewDefault()
	}
	if deps.IdleJudge == nil {
		deps.IdleJudge = NewIdleJudge(
			deps.Config.Timeouts.IdleSuspendAfter,
			deps.Config.Timeouts.IdleConfirm,
			deps.CPUIdleMax,
		)
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.LogOutput == nil {
		deps.LogOutput = os.Stderr
	}
	if deps.IdleCheckEvery <= 0 {
		deps.IdleCheckEvery = 10 * time.Second
	}
	if deps.ControlFactory == nil {
		rev := deps.Revealer
		deps.ControlFactory = func(socketPath string, tok secret.Secret) ControlClient {
			return NewUDSControlClient(socketPath, tok, rev)
		}
	}

	slotsMax := deps.Config.SlotsMax
	if slotsMax <= 0 {
		slotsMax = 1
	}

	m := &SlotManager{
		deps:        deps,
		slots:       make([]*slotEntry, slotsMax),
		bySandbox:   make(map[string]*slotEntry),
		transitions: make(chan Transition, 256),
	}

	if deps.Metrics != nil {
		m.mSlotsTotal = deps.Metrics.Gauge(supmetrics.SlotsTotal, "Total sandbox slots")
		m.mSlotsUsed = deps.Metrics.Gauge(supmetrics.SlotsUsed, "Used sandbox slots")
		m.mSlotsWarm = deps.Metrics.Gauge(supmetrics.SlotsWarm, "Warm free sandbox slots")
		m.mSlotState = deps.Metrics.Gauge(supmetrics.SlotState, "Slots by state")
		m.mActiveTurns = deps.Metrics.Gauge(supmetrics.ActiveTurns, "Active agent turns across slots")
		m.mSlotMemory = deps.Metrics.Gauge(supmetrics.SlotMemoryBytes, "Per-slot memory usage bytes")
		m.mSlotPids = deps.Metrics.Gauge(supmetrics.SlotPids, "Per-slot process count")
		m.mSlotCPU = deps.Metrics.Gauge(supmetrics.SlotCPUSecondsTotal, "Per-slot cumulative CPU seconds")
		m.mIsolationLevel = deps.Metrics.Gauge(supmetrics.IsolationLevel, "Active isolation level")
		m.mStartDuration = deps.Metrics.Histogram(supmetrics.StartDuration, "Slot start duration seconds", supmetrics.StartBuckets)
		m.mRevokeDuration = deps.Metrics.Histogram(supmetrics.RevokeDuration, "Slot revoke duration seconds", supmetrics.RevokeBuckets)
		m.mPodDeletionCost = deps.Metrics.Gauge(supmetrics.PodDeletionCost, "K8s pod deletion cost")

		if deps.Probe.Level != "" {
			m.mIsolationLevel.Set(1, pkgmetrics.Labels{supmetrics.LabelLevel: string(deps.Probe.Level)})
		}
		m.refreshMetricsLocked()
	}

	return m
}

// SetOnRevoke installs the proxy connection-closing hook invoked on Revoke/Stop.
func (m *SlotManager) SetOnRevoke(fn RevokeHook) {
	m.onRevoke.Store(&fn)
}

// SetProxyStats installs the callback returning live proxy stats per sandbox.
func (m *SlotManager) SetProxyStats(fn ProxyStatsFunc) {
	m.proxyStats.Store(&fn)
}

// SetPodDraining toggles pod-level draining state (causes /readyz 503 and rejects new ensures).
func (m *SlotManager) SetPodDraining(draining bool) {
	m.podDraining.Store(draining)
}

// Transitions returns the state transition stream.
func (m *SlotManager) Transitions() <-chan Transition {
	return m.transitions
}

// Ensure idempotently ensures sandboxID is running in a slot.
func (m *SlotManager) Ensure(ctx context.Context, req southboundv1.EnsureRequest) (Slot, error) {
	if m.podDraining.Load() {
		return Slot{}, ErrDraining
	}
	if err := ids.ValidateSandboxID(ids.SandboxID(req.InstanceID)); err != nil {
		return Slot{}, fmt.Errorf("%w: %v", ErrInvalidSandboxID, err)
	}

	mode := req.Mode
	if mode == "" {
		mode = m.deps.Config.DefaultMode
	}
	if !probe.IsModeAllowed(m.deps.Probe, mode) {
		return Slot{}, fmt.Errorf("%w: mode=%s level=%s", ErrModeRejected, mode, m.deps.Probe.Level)
	}

	network := req.Network
	if network == "" {
		network = m.deps.Config.DefaultNetwork
		if mode == southboundv1.ModeAutonomousAgent && m.deps.Probe.NetnsAvailable {
			network = southboundv1.NetworkIsolated
		}
	}
	if network == southboundv1.NetworkIsolated && !m.deps.Probe.NetnsAvailable {
		return Slot{}, fmt.Errorf("%w: isolated network requested but pasta is unavailable", ErrModeRejected)
	}

	limits := mergeLimits(m.deps.Config.DefaultLimits, req.Limits)
	startTime := m.deps.Clock.Now()

	for {
		m.mu.Lock()
		if existing, ok := m.bySandbox[req.InstanceID]; ok {
			switch existing.state {
			case southboundv1.SlotReady, southboundv1.SlotBusy:
				if req.Generation != 0 && req.Generation < existing.generation {
					m.mu.Unlock()
					return Slot{}, fmt.Errorf("%w: generation %d < %d", ErrConflict, req.Generation, existing.generation)
				}
				if req.Lease.Epoch < existing.leaseEpoch {
					m.mu.Unlock()
					return Slot{}, fmt.Errorf("%w: epoch %d < %d", ErrStaleEpoch, req.Lease.Epoch, existing.leaseEpoch)
				}
				if req.Lease.Epoch > existing.leaseEpoch {
					existing.leaseEpoch = req.Lease.Epoch
				}
				if req.Idle.SuspendAfterSeconds > 0 {
					if judge, ok := m.deps.IdleJudge.(*FourSignalIdleJudge); ok {
						judge.SetSuspendAfter(req.InstanceID, time.Duration(req.Idle.SuspendAfterSeconds)*time.Second)
					}
				}
				snap := snapshotEntry(existing)
				m.mu.Unlock()
				return snap, nil

			case southboundv1.SlotPreparing, southboundv1.SlotStarting:
				readyCh := existing.readyCh
				m.mu.Unlock()
				select {
				case <-readyCh:
					if existing.startErr != nil {
						return Slot{}, existing.startErr
					}
					continue
				case <-ctx.Done():
					return Slot{}, ctx.Err()
				}

			case southboundv1.SlotDraining, southboundv1.SlotStopping, southboundv1.SlotRevoking, southboundv1.SlotFailed:
				freedCh := existing.freedCh
				m.mu.Unlock()
				select {
				case <-freedCh:
					continue
				case <-ctx.Done():
					return Slot{}, ctx.Err()
				}
			}
		}

		// Allocate a free slot index.
		slotIdx := -1
		for i, e := range m.slots {
			if e == nil {
				slotIdx = i
				break
			}
		}
		if slotIdx < 0 {
			m.mu.Unlock()
			return Slot{}, ErrNoCapacity
		}

		now := m.deps.Clock.Now()
		entry := &slotEntry{
			index:          slotIdx,
			sandboxID:      req.InstanceID,
			generation:     req.Generation,
			state:          southboundv1.SlotFree,
			mode:           mode,
			network:        network,
			limits:         limits,
			leaseEpoch:     req.Lease.Epoch,
			leaseHolder:    req.Lease.Holder,
			hostRunDir:     filepath.Join(m.deps.Config.Paths.RunDir, strconv.Itoa(slotIdx)),
			hostSocketPath: filepath.Join(m.deps.Config.Paths.RunDir, strconv.Itoa(slotIdx), "gatekeeper.sock"),
			startedAt:      now,
			lastActiveAt:   now,
			readyCh:        make(chan struct{}),
			freedCh:        make(chan struct{}),
		}
		if err := m.transitionLocked(entry, southboundv1.SlotPreparing, "ensure"); err != nil {
			m.mu.Unlock()
			return Slot{}, err
		}
		m.slots[slotIdx] = entry
		m.bySandbox[req.InstanceID] = entry
		m.refreshMetricsLocked()
		m.mu.Unlock()

		// Perform out-of-lock preparation and startup.
		err := m.startSlot(ctx, entry, req, startTime)
		if err != nil {
			entry.startErr = err
			close(entry.readyCh)
			m.cleanupFailedSlot(ctx, entry, err.Error())
			return Slot{}, err
		}

		if req.Idle.SuspendAfterSeconds > 0 {
			if judge, ok := m.deps.IdleJudge.(*FourSignalIdleJudge); ok {
				judge.SetSuspendAfter(req.InstanceID, time.Duration(req.Idle.SuspendAfterSeconds)*time.Second)
			}
		}

		close(entry.readyCh)
		m.mu.Lock()
		snap := snapshotEntry(entry)
		m.mu.Unlock()
		return snap, nil
	}
}

func (m *SlotManager) startSlot(ctx context.Context, entry *slotEntry, req southboundv1.EnsureRequest, startTime time.Time) error {
	// 1. Resolve & prepare mounts.
	mounts := req.Mounts
	if len(mounts) == 0 {
		mounts = []southboundv1.Mount{
			{Kind: southboundv1.MountAppHome, Source: filepath.Join("sandboxes", req.InstanceID, "dsh-home")},
			{Kind: southboundv1.MountWorkspace, Source: filepath.Join("sandboxes", req.InstanceID, "workspace")},
		}
	}
	plans := make([]storage.MountPlan, 0, len(mounts))
	for _, mt := range mounts {
		plan, err := m.deps.Storage.Resolve(req.InstanceID, mt)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidMount, err)
		}
		plans = append(plans, plan)
	}
	if err := m.deps.Storage.Prepare(ctx, plans); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidMount, err)
	}

	// 2. Acquire fencing storage lock.
	lockDir := filepath.Join(m.deps.Config.Paths.StorageRoot, "sandboxes", req.InstanceID)
	entry.lockDir = lockDir
	lf := storage.LockFile{
		SandboxID:  req.InstanceID,
		Holder:     req.Lease.Holder,
		Epoch:      req.Lease.Epoch,
		Generation: req.Generation,
		AcquiredAt: m.deps.Clock.Now().UTC(),
	}
	if err := m.deps.Locker.Acquire(ctx, lockDir, lf); err != nil {
		if errors.Is(err, storage.ErrStaleEpoch) {
			return fmt.Errorf("%w: %v", ErrStaleEpoch, err)
		}
		if errors.Is(err, storage.ErrLockHeld) {
			return fmt.Errorf("%w: %v", ErrConflict, err)
		}
		return err
	}

	// 3. Prepare host-side private 0700 slot run dir and clean stale socket.
	if err := os.MkdirAll(entry.hostRunDir, 0o700); err != nil {
		return fmt.Errorf("slot: mkdir run dir %q: %w", entry.hostRunDir, err)
	}
	if err := os.Chmod(entry.hostRunDir, 0o700); err != nil {
		return fmt.Errorf("slot: chmod run dir %q: %w", entry.hostRunDir, err)
	}
	_ = os.Remove(entry.hostSocketPath)

	// 4. Generate 3 CSPRNG secrets.
	gkTok, err := m.deps.Secrets.Generate(ctx, secret.DefaultTokenBytes)
	if err != nil {
		return fmt.Errorf("slot: generate gatekeeper token: %w", err)
	}
	supTok, err := m.deps.Secrets.Generate(ctx, secret.DefaultTokenBytes)
	if err != nil {
		return fmt.Errorf("slot: generate supervisor token: %w", err)
	}
	intTok, err := m.deps.Secrets.Generate(ctx, secret.DefaultTokenBytes)
	if err != nil {
		return fmt.Errorf("slot: generate internal token: %w", err)
	}
	entry.secrets = Secrets{
		GatekeeperToken: gkTok,
		SupervisorToken: supTok,
		InternalToken:   intTok,
	}

	// 5. Build outer bwrap argv.
	patches := collectExistingPatches(m.deps.Config.Paths, entry.mode)
	argv, err := m.deps.Builder.Build(sandbox.OuterSpec{
		Slot:           entry.index,
		Mode:           entry.mode,
		Network:        entry.network,
		HostSlotRunDir: entry.hostRunDir,
		Mounts:         plans,
		TmpBytes:       int64(entry.limits.TmpMiB) * 1024 * 1024,
		HeapMiB:        entry.limits.HeapMiB,
		Patches:        patches,
	})
	if err != nil {
		return fmt.Errorf("slot: build outer argv: %w", err)
	}

	// 6. Create fd3 secret pipe.
	pipeR, pipeW, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("slot: create fd3 pipe: %w", err)
	}

	m.mu.Lock()
	if err := m.transitionLocked(entry, southboundv1.SlotStarting, "spawning"); err != nil {
		m.mu.Unlock()
		_ = pipeR.Close()
		_ = pipeW.Close()
		return err
	}
	m.mu.Unlock()

	// 7. Spawn outer bwrap with redacted stdout/stderr and fd 3 = pipeR.
	stdoutW := m.deps.Redactor.Wrap(m.deps.LogOutput)
	stderrW := m.deps.Redactor.Wrap(m.deps.LogOutput)
	group, err := m.deps.Spawner.Spawn(ctx, procs.SpawnSpec{
		Path:       argv.Path,
		Args:       argv.Args,
		Env:        argv.Env,
		ExtraFiles: []*os.File{pipeR},
		Stdout:     func(b []byte) { _, _ = stdoutW.Write(b) },
		Stderr:     func(b []byte) { _, _ = stderrW.Write(b) },
	})
	_ = pipeR.Close()
	if err != nil {
		_ = pipeW.Close()
		return fmt.Errorf("slot: spawn process: %w", err)
	}
	entry.group = group

	// 8. Deliver secrets over fd 3 and close write end immediately.
	if err := m.deps.Deliverer.Deliver(pipeW, entry.secrets, sandbox.GatekeeperSocket); err != nil {
		return fmt.Errorf("slot: deliver fd3 secrets: %w", err)
	}

	// 9. Apply resource controls (R1 cgroup / R2 watchdog).
	if m.deps.Resources != nil {
		if err := m.deps.Resources.Apply(ctx, entry.index, entry.group, entry.limits); err != nil {
			return fmt.Errorf("slot: apply resources: %w", err)
		}
	}

	// 10. Attach per-slot pasta netns if isolated.
	if entry.network == southboundv1.NetworkIsolated && m.deps.Netns != nil && m.deps.Netns.Available() {
		closer, err := m.deps.Netns.Attach(ctx, entry.group.PID, sandbox.EgressPolicy{
			DenyCIDRs: []string{"169.254.169.254/32"},
		})
		if err != nil {
			return fmt.Errorf("slot: attach pasta netns: %w", err)
		}
		entry.netnsCloser = closer
	}

	// 11. Poll UDS readiness (connect + GET /internal/control/runtime-state 200).
	ctrl := m.deps.ControlFactory(entry.hostSocketPath, entry.secrets.SupervisorToken)
	entry.ctrl = ctrl

	if err := m.waitReady(ctx, entry); err != nil {
		return err
	}

	// 12. Inject Auth over supervisor control channel (memory only, never logged/persisted).
	if req.Auth != nil {
		authRaw, err := json.Marshal(req.Auth)
		if err != nil {
			return fmt.Errorf("slot: marshal auth injection: %w", err)
		}
		defer secret.Zeroize(authRaw)
		if _, err := ctrl.Forward(ctx, southboundv1.ControlAuth, authRaw); err != nil {
			return fmt.Errorf("slot: inject auth: %w", err)
		}
	}

	// 13. Transition Starting -> Ready.
	m.mu.Lock()
	entry.lastActiveAt = m.deps.Clock.Now()
	err = m.transitionLocked(entry, southboundv1.SlotReady, "uds-ready")
	m.refreshMetricsLocked()
	m.mu.Unlock()
	if err != nil {
		return err
	}

	if m.mStartDuration != nil {
		m.mStartDuration.Observe(m.deps.Clock.Now().Sub(startTime).Seconds(), nil)
	}
	return nil
}

func (m *SlotManager) waitReady(ctx context.Context, entry *slotEntry) error {
	deadline := m.deps.Clock.Now().Add(m.deps.Config.Timeouts.StartReady)
	tk := m.deps.Clock.NewTicker(25 * time.Millisecond)
	defer tk.Stop()

	for {
		if r, ok := m.deps.Reaper.(*procs.OSReaper); ok {
			if ev, exited := r.Reaped(entry.group.PID); exited {
				return fmt.Errorf("slot: process %d exited during startup (code=%d signal=%v)", entry.group.PID, ev.ExitCode, ev.Signal)
			}
		}

		pollCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		snap, err := entry.ctrl.RuntimeState(pollCtx)
		cancel()
		if err == nil {
			m.mu.Lock()
			entry.lastRuntime = snap
			m.mu.Unlock()
			return nil
		}

		if !m.deps.Clock.Now().Before(deadline) {
			return fmt.Errorf("slot: readiness timeout after %s (last err: %v)", m.deps.Config.Timeouts.StartReady, err)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tk.C():
		}
	}
}

func (m *SlotManager) cleanupFailedSlot(ctx context.Context, entry *slotEntry, reason string) {
	cleanupCtx, cancel := context.WithTimeout(context.Background(), m.deps.Config.Timeouts.RevokeDeadline)
	defer cancel()

	if entry.group.PID > 0 && m.deps.Killer != nil {
		_ = m.deps.Killer.Kill(entry.group)
		_ = m.deps.Killer.WaitEmpty(cleanupCtx, entry.group)
	}
	if entry.netnsCloser != nil {
		_ = entry.netnsCloser.Close()
	}
	if m.deps.Resources != nil {
		_ = m.deps.Resources.Release(cleanupCtx, entry.index)
	}
	if entry.lockDir != "" && m.deps.Locker != nil {
		_ = m.deps.Locker.Release(cleanupCtx, entry.lockDir, storage.LockFile{
			SandboxID: entry.sandboxID,
			Holder:    entry.leaseHolder,
			Epoch:     entry.leaseEpoch,
		})
	}
	_ = os.Remove(entry.hostSocketPath)

	m.mu.Lock()
	if CanTransition(entry.state, southboundv1.SlotFailed) {
		_ = m.transitionLocked(entry, southboundv1.SlotFailed, reason)
	}
	if CanTransition(entry.state, southboundv1.SlotFree) {
		_ = m.transitionLocked(entry, southboundv1.SlotFree, "cleanup")
	}
	m.releaseEntryLocked(entry)
	m.mu.Unlock()
}

// Get returns a snapshot of sandboxID if present.
func (m *SlotManager) Get(sandboxID string) (Slot, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.bySandbox[sandboxID]
	if !ok {
		return Slot{}, false
	}
	return snapshotEntry(e), true
}

// Status returns the full wire SlotStatus including live usage and runtime snapshot.
func (m *SlotManager) Status(ctx context.Context, sandboxID string) (southboundv1.SlotStatus, error) {
	m.mu.Lock()
	e, ok := m.bySandbox[sandboxID]
	if !ok {
		m.mu.Unlock()
		return southboundv1.SlotStatus{}, ErrNotFound
	}
	snap := snapshotEntry(e)
	ctrl := e.ctrl
	rt := e.lastRuntime
	m.mu.Unlock()

	var usage southboundv1.Usage
	if m.deps.Resources != nil {
		if u, err := m.deps.Resources.Usage(ctx, snap.Index); err == nil {
			usage = southboundv1.Usage{
				MemoryBytes: u.MemoryBytes,
				Pids:        u.Pids,
				CPUSeconds:  u.CPU.Seconds(),
			}
		}
	}
	if ctrl != nil && (snap.State == southboundv1.SlotReady || snap.State == southboundv1.SlotBusy) {
		qCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		if liveRT, err := ctrl.RuntimeState(qCtx); err == nil {
			rt = liveRT
		}
		cancel()
	}

	return southboundv1.SlotStatus{
		InstanceID:     snap.SandboxID,
		Generation:     snap.Generation,
		Slot:           snap.Index,
		State:          snap.State,
		Mode:           snap.Mode,
		Network:        snap.Network,
		IsolationLevel: m.deps.Probe.Level,
		LeaseEpoch:     snap.LeaseEpoch,
		StartedAt:      snap.StartedAt,
		LastActiveAt:   snap.LastActiveAt,
		Usage:          usage,
		Runtime:        rt,
	}, nil
}

// List returns snapshots of all occupied slots.
func (m *SlotManager) List() []Slot {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Slot, 0, len(m.bySandbox))
	for _, e := range m.bySandbox {
		out = append(out, snapshotEntry(e))
	}
	return out
}

// Drain gracefully drains sandboxID, waits for active turns up to deadline, stops the slot, and releases locks.
func (m *SlotManager) Drain(ctx context.Context, sandboxID string, deadline time.Duration) error {
	if deadline <= 0 {
		deadline = m.deps.Config.Timeouts.DrainDeadline
	}

	m.mu.Lock()
	entry, ok := m.bySandbox[sandboxID]
	if !ok {
		m.mu.Unlock()
		return ErrNotFound
	}
	if entry.state == southboundv1.SlotDraining || entry.state == southboundv1.SlotStopping {
		freedCh := entry.freedCh
		m.mu.Unlock()
		select {
		case <-freedCh:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := m.transitionLocked(entry, southboundv1.SlotDraining, "drain"); err != nil {
		m.mu.Unlock()
		return err
	}
	ctrl := entry.ctrl
	m.refreshMetricsLocked()
	m.mu.Unlock()

	drainDeadline := m.deps.Clock.Now().Add(deadline)
	if ctrl != nil {
		dCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_ = ctrl.Drain(dCtx)
		cancel()

		tk := m.deps.Clock.NewTicker(100 * time.Millisecond)
		for m.deps.Clock.Now().Before(drainDeadline) {
			qCtx, qCancel := context.WithTimeout(ctx, 500*time.Millisecond)
			snap, err := ctrl.RuntimeState(qCtx)
			qCancel()
			if err != nil || snap.ActiveTurns == 0 {
				break
			}
			select {
			case <-ctx.Done():
				tk.Stop()
				goto stopPhase
			case <-tk.C():
			}
		}
		tk.Stop()
	}

stopPhase:
	m.mu.Lock()
	// Check if a concurrent Revoke already took over this entry.
	if entry.state == southboundv1.SlotRevoking || entry.state == southboundv1.SlotFree {
		freedCh := entry.freedCh
		m.mu.Unlock()
		select {
		case <-freedCh:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := m.transitionLocked(entry, southboundv1.SlotStopping, "drain-complete"); err != nil {
		m.mu.Unlock()
		return err
	}
	m.refreshMetricsLocked()
	m.mu.Unlock()

	if hook := m.onRevoke.Load(); hook != nil && *hook != nil {
		(*hook)(sandboxID)
	}

	stopCtx, cancel := context.WithTimeout(context.Background(), m.deps.Config.Timeouts.StopGrace+2*time.Second)
	defer cancel()

	if entry.group.PID > 0 && m.deps.Killer != nil {
		_ = m.deps.Killer.Terminate(stopCtx, entry.group, m.deps.Config.Timeouts.StopGrace)
	}
	m.teardownResources(stopCtx, entry)

	m.mu.Lock()
	if CanTransition(entry.state, southboundv1.SlotFree) {
		_ = m.transitionLocked(entry, southboundv1.SlotFree, "stopped")
	}
	m.releaseEntryLocked(entry)
	m.mu.Unlock()
	return nil
}

// Revoke immediately cuts all live proxy connections, kills the process tree,
// waits for the PID namespace to empty (< 2s target), and releases locks.
func (m *SlotManager) Revoke(ctx context.Context, sandboxID string) error {
	start := m.deps.Clock.Now()

	m.mu.Lock()
	entry, ok := m.bySandbox[sandboxID]
	if !ok {
		m.mu.Unlock()
		return ErrNotFound
	}
	if entry.state == southboundv1.SlotRevoking {
		freedCh := entry.freedCh
		m.mu.Unlock()
		select {
		case <-freedCh:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := m.transitionLocked(entry, southboundv1.SlotRevoking, "revoke"); err != nil {
		m.mu.Unlock()
		return err
	}
	m.refreshMetricsLocked()
	m.mu.Unlock()

	// t0: immediately cut all live HTTP/WS connections (WS 1008).
	if hook := m.onRevoke.Load(); hook != nil && *hook != nil {
		(*hook)(sandboxID)
	}

	revokeCtx, cancel := context.WithTimeout(context.Background(), m.deps.Config.Timeouts.RevokeDeadline)
	defer cancel()

	// t0+ms: hard-kill entire process group / cgroup.
	if entry.group.PID > 0 && m.deps.Killer != nil {
		_ = m.deps.Killer.Kill(entry.group)
		if err := m.deps.Killer.WaitEmpty(revokeCtx, entry.group); err != nil {
			m.deps.Logger.Warn("slot revoke WaitEmpty exceeded deadline",
				"instanceId", sandboxID, "slot", entry.index, "err", err)
		}
	}

	m.teardownResources(revokeCtx, entry)

	elapsed := m.deps.Clock.Now().Sub(start)
	if elapsed > 1500*time.Millisecond {
		m.deps.Logger.Warn("slot revoke exceeded 1.5s alert threshold",
			"instanceId", sandboxID, "slot", entry.index, "elapsed", elapsed)
	}

	m.mu.Lock()
	if CanTransition(entry.state, southboundv1.SlotFree) {
		_ = m.transitionLocked(entry, southboundv1.SlotFree, "revoked")
	}
	m.releaseEntryLocked(entry)
	m.mu.Unlock()

	if m.mRevokeDuration != nil {
		m.mRevokeDuration.Observe(elapsed.Seconds(), nil)
	}
	return nil
}

func (m *SlotManager) teardownResources(ctx context.Context, entry *slotEntry) {
	if uc, ok := entry.ctrl.(*UDSControlClient); ok {
		uc.CloseIdleConnections()
	}
	if entry.netnsCloser != nil {
		_ = entry.netnsCloser.Close()
	}
	if m.deps.Resources != nil {
		_ = m.deps.Resources.Release(ctx, entry.index)
	}
	if entry.lockDir != "" && m.deps.Locker != nil {
		_ = m.deps.Locker.Release(ctx, entry.lockDir, storage.LockFile{
			SandboxID: entry.sandboxID,
			Holder:    entry.leaseHolder,
			Epoch:     entry.leaseEpoch,
		})
	}
	if judge, ok := m.deps.IdleJudge.(*FourSignalIdleJudge); ok {
		judge.Forget(entry.sandboxID)
	}
	_ = os.Remove(entry.hostSocketPath)
}

// Control returns the southbound ControlClient of a Ready or Busy slot.
func (m *SlotManager) Control(sandboxID string) (ControlClient, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.bySandbox[sandboxID]
	if !ok {
		return nil, ErrNotFound
	}
	if e.state != southboundv1.SlotReady && e.state != southboundv1.SlotBusy {
		return nil, fmt.Errorf("%w: state=%s", ErrNotReady, e.state)
	}
	return e.ctrl, nil
}

// Dialer returns a UDS dial function targeting the slot's Gatekeeper socket.
func (m *SlotManager) Dialer(sandboxID string) (func(ctx context.Context) (net.Conn, error), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.bySandbox[sandboxID]
	if !ok {
		return nil, ErrNotFound
	}
	if e.state != southboundv1.SlotReady && e.state != southboundv1.SlotBusy {
		return nil, fmt.Errorf("%w: state=%s", ErrNotReady, e.state)
	}
	sockPath := e.hostSocketPath
	return func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sockPath)
	}, nil
}

// GatekeeperToken returns the data-plane bearer token of a Ready or Busy slot.
func (m *SlotManager) GatekeeperToken(sandboxID string) (secret.Secret, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.bySandbox[sandboxID]
	if !ok {
		return secret.Secret{}, ErrNotFound
	}
	if e.state != southboundv1.SlotReady && e.state != southboundv1.SlotBusy {
		return secret.Secret{}, fmt.Errorf("%w: state=%s", ErrNotReady, e.state)
	}
	return e.secrets.GatekeeperToken, nil
}

// Capacity computes current supervisor capacity and watermarks.
func (m *SlotManager) Capacity() southboundv1.Capacity {
	m.mu.Lock()
	used := len(m.bySandbox)
	total := len(m.slots)
	activeTurns := 0
	for _, e := range m.bySandbox {
		activeTurns += e.lastRuntime.ActiveTurns
	}
	m.mu.Unlock()

	warm := total - used
	if warm < 0 {
		warm = 0
	}
	return southboundv1.Capacity{
		SlotsTotal:           total,
		SlotsUsed:            used,
		SlotsWarm:            warm,
		ActiveTurns:          activeTurns,
		Draining:             m.podDraining.Load(),
		IsolationLevel:       m.deps.Probe.Level,
		MemoryAvailableBytes: readMemAvailableBytes(),
	}
}

// RunBackground monitors resource breaches, unexpected child exits, and four-signal idle suspension.
func (m *SlotManager) RunBackground(ctx context.Context) error {
	idleTicker := m.deps.Clock.NewTicker(m.deps.IdleCheckEvery)
	defer idleTicker.Stop()

	var breachCh <-chan resources.Breach
	if m.deps.Resources != nil {
		breachCh = m.deps.Resources.Breaches()
	}
	var exitCh <-chan procs.ExitEvent
	if m.deps.Reaper != nil {
		exitCh = m.deps.Reaper.Exits()
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case b, ok := <-breachCh:
			if !ok {
				breachCh = nil
				continue
			}
			m.handleBreach(ctx, b)
		case ev, ok := <-exitCh:
			if !ok {
				exitCh = nil
				continue
			}
			m.handleExit(ctx, ev)
		case <-idleTicker.C():
			m.CheckIdleOnce(ctx)
		}
	}
}

// CheckIdleOnce runs one synchronous evaluation of all Ready/Busy slots against
// the four-signal idle judge and triggers Drain for slots confirmed idle.
func (m *SlotManager) CheckIdleOnce(ctx context.Context) {
	m.mu.Lock()
	candidates := make([]*slotEntry, 0, len(m.bySandbox))
	for _, e := range m.bySandbox {
		if e.state == southboundv1.SlotReady || e.state == southboundv1.SlotBusy {
			candidates = append(candidates, e)
		}
	}
	m.mu.Unlock()

	now := m.deps.Clock.Now()
	statsFnPtr := m.proxyStats.Load()

	for _, entry := range candidates {
		var rt southboundv1.RuntimeSnapshot
		if entry.ctrl != nil {
			qCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			if s, err := entry.ctrl.RuntimeState(qCtx); err == nil {
				rt = s
			}
			cancel()
		}

		var inflightHTTP, liveWS int
		var lastByteAt time.Time
		if statsFnPtr != nil && *statsFnPtr != nil {
			inflightHTTP, liveWS, lastByteAt = (*statsFnPtr)(entry.sandboxID)
		}

		var cpuDelta time.Duration
		if m.deps.Resources != nil {
			if u, err := m.deps.Resources.Usage(ctx, entry.index); err == nil {
				if entry.hasLastCPU && u.CPU >= entry.lastCPU {
					cpuDelta = u.CPU - entry.lastCPU
				}
				entry.lastCPU = u.CPU
				entry.hasLastCPU = true
				if m.mSlotMemory != nil {
					lbl := pkgmetrics.Labels{supmetrics.LabelSlot: strconv.Itoa(entry.index)}
					m.mSlotMemory.Set(float64(u.MemoryBytes), lbl)
					m.mSlotPids.Set(float64(u.Pids), lbl)
					m.mSlotCPU.Set(u.CPU.Seconds(), lbl)
				}
			}
		}

		busy := rt.ActiveTurns > 0 || rt.ActiveTerminals > 0 || liveWS > 0 || inflightHTTP > 0
		m.mu.Lock()
		entry.lastRuntime = rt
		if busy {
			entry.lastActiveAt = now
			if entry.state == southboundv1.SlotReady {
				_ = m.transitionLocked(entry, southboundv1.SlotBusy, "active")
			}
		} else if entry.state == southboundv1.SlotBusy {
			_ = m.transitionLocked(entry, southboundv1.SlotReady, "idle")
		}
		if lastByteAt.IsZero() {
			lastByteAt = entry.lastActiveAt
		}
		m.refreshMetricsLocked()
		m.mu.Unlock()

		sig := IdleSignals{
			ActiveTurns:     rt.ActiveTurns,
			ActiveTerminals: rt.ActiveTerminals,
			Draining:        rt.Draining,
			LiveWS:          liveWS,
			InflightHTTP:    inflightHTTP,
			LastByteAt:      lastByteAt,
			CPUDelta:        cpuDelta,
		}
		if m.deps.IdleJudge.Observe(entry.sandboxID, sig, now) {
			sbID := entry.sandboxID
			go func() {
				_ = m.Drain(context.Background(), sbID, m.deps.Config.Timeouts.DrainDeadline)
			}()
		}
	}
}

func (m *SlotManager) handleBreach(ctx context.Context, b resources.Breach) {
	m.mu.Lock()
	var sandboxID string
	if b.Slot >= 0 && b.Slot < len(m.slots) && m.slots[b.Slot] != nil {
		sandboxID = m.slots[b.Slot].sandboxID
	}
	m.mu.Unlock()
	if sandboxID == "" {
		return
	}
	m.deps.Logger.Warn("resource breach detected; revoking slot",
		"instanceId", sandboxID, "slot", b.Slot, "kind", b.Kind,
		"memBytes", b.Usage.MemoryBytes, "pids", b.Usage.Pids)
	go func() {
		_ = m.Revoke(ctx, sandboxID)
	}()
}

func (m *SlotManager) handleExit(ctx context.Context, ev procs.ExitEvent) {
	m.mu.Lock()
	var victim *slotEntry
	for _, e := range m.bySandbox {
		if e.group.PID == ev.PID && (e.state == southboundv1.SlotReady || e.state == southboundv1.SlotBusy) {
			victim = e
			break
		}
	}
	m.mu.Unlock()
	if victim == nil {
		return
	}
	m.deps.Logger.Warn("slot root process exited unexpectedly; cleaning up",
		"instanceId", victim.sandboxID, "slot", victim.index, "pid", ev.PID, "code", ev.ExitCode)
	go func() {
		_ = m.Revoke(ctx, victim.sandboxID)
	}()
}

func (m *SlotManager) transitionLocked(entry *slotEntry, to State, reason string) error {
	from := entry.state
	if err := ValidateTransition(from, to); err != nil {
		return err
	}
	entry.state = to
	tr := Transition{
		SandboxID: entry.sandboxID,
		Slot:      entry.index,
		From:      from,
		To:        to,
		Reason:    reason,
		At:        m.deps.Clock.Now(),
	}
	select {
	case m.transitions <- tr:
	default:
	}
	return nil
}

func (m *SlotManager) releaseEntryLocked(entry *slotEntry) {
	if entry.index >= 0 && entry.index < len(m.slots) && m.slots[entry.index] == entry {
		m.slots[entry.index] = nil
	}
	if cur, ok := m.bySandbox[entry.sandboxID]; ok && cur == entry {
		delete(m.bySandbox, entry.sandboxID)
	}
	select {
	case <-entry.freedCh:
	default:
		close(entry.freedCh)
	}
	m.refreshMetricsLocked()
}

func (m *SlotManager) refreshMetricsLocked() {
	if m.mSlotsTotal == nil {
		return
	}
	total := len(m.slots)
	used := len(m.bySandbox)
	warm := total - used
	if warm < 0 {
		warm = 0
	}
	m.mSlotsTotal.Set(float64(total), nil)
	m.mSlotsUsed.Set(float64(used), nil)
	m.mSlotsWarm.Set(float64(warm), nil)

	stateCounts := map[State]int{
		southboundv1.SlotFree:      warm,
		southboundv1.SlotPreparing: 0,
		southboundv1.SlotStarting:  0,
		southboundv1.SlotReady:     0,
		southboundv1.SlotBusy:      0,
		southboundv1.SlotDraining:  0,
		southboundv1.SlotStopping:  0,
		southboundv1.SlotRevoking:  0,
		southboundv1.SlotFailed:    0,
	}
	activeTurns := 0
	for _, e := range m.bySandbox {
		stateCounts[e.state]++
		activeTurns += e.lastRuntime.ActiveTurns
	}
	for st, cnt := range stateCounts {
		m.mSlotState.Set(float64(cnt), pkgmetrics.Labels{supmetrics.LabelState: string(st)})
	}
	m.mActiveTurns.Set(float64(activeTurns), nil)
	m.mPodDeletionCost.Set(supmetrics.PodDeletionCostValue(used, activeTurns), nil)
}

func snapshotEntry(e *slotEntry) Slot {
	return Slot{
		Index:          e.index,
		SandboxID:      e.sandboxID,
		Generation:     e.generation,
		State:          e.state,
		Mode:           e.mode,
		Network:        e.network,
		Limits:         e.limits,
		LeaseEpoch:     e.leaseEpoch,
		HostSocketPath: e.hostSocketPath,
		PID:            e.group.PID,
		StartedAt:      e.startedAt,
		LastActiveAt:   e.lastActiveAt,
	}
}

func mergeLimits(def, req southboundv1.Limits) southboundv1.Limits {
	out := def
	if req.MemoryMiB > 0 {
		out.MemoryMiB = req.MemoryMiB
	}
	if req.CPUMilli > 0 {
		out.CPUMilli = req.CPUMilli
	}
	if req.Pids > 0 {
		out.Pids = req.Pids
	}
	if req.TmpMiB > 0 {
		out.TmpMiB = req.TmpMiB
	}
	if req.HeapMiB > 0 {
		out.HeapMiB = req.HeapMiB
	}
	return out
}

func collectExistingPatches(paths config.Paths, mode southboundv1.Mode) []string {
	var candidates []string
	if paths.BasePatch != "" {
		candidates = append(candidates, paths.BasePatch)
	}
	if paths.OverlayDir != "" {
		candidates = append(candidates,
			filepath.Join(paths.OverlayDir, "cordis.overlay.yml"),
			filepath.Join(paths.OverlayDir, fmt.Sprintf("cordis.mode.%s.yml", mode)),
		)
	}
	out := make([]string, 0, len(candidates))
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func readMemAvailableBytes() int64 {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "MemAvailable:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				kb, err := strconv.ParseInt(fields[1], 10, 64)
				if err == nil {
					return kb * 1024
				}
			}
		}
	}
	return 0
}
