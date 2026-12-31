package wake

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/scheduler"
	"github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

// FailureHook is optionally notified when a Click-to-Wake attempt fails or times out.
type FailureHook func(ctx context.Context, target ids.NodeKey, sandboxID ids.SandboxID, reason string)

// Config configures DefaultCoordinator.
type Config struct {
	Pending       PendingStore
	Mesh          mesh.Registry
	Scheduler     scheduler.Scheduler
	Router        signal.Router
	Clock         clock.Clock
	HoldTTL       time.Duration
	RetryAfter    time.Duration
	SweepInterval time.Duration
	OnWakeFailed  FailureHook
}

type wakeCall struct {
	done      chan struct{}
	placement scheduler.Placement
	err       error
}

// DefaultCoordinator implements Coordinator (including signal.Interceptor) with
// singleflight deduplication for both Click-to-Wake signaling and data-plane wake.
type DefaultCoordinator struct {
	pending       PendingStore
	mesh          mesh.Registry
	scheduler     scheduler.Scheduler
	router        signal.Router
	clk           clock.Clock
	holdTTL       time.Duration
	retryAfter    time.Duration
	sweepInterval time.Duration
	onWakeFailed  FailureHook

	mu          sync.Mutex
	inFlight    map[ids.SandboxID]*wakeCall
	activeCount atomic.Int64
}

// NewCoordinator constructs a DefaultCoordinator.
func NewCoordinator(cfg Config) *DefaultCoordinator {
	clk := cfg.Clock
	if clk == nil {
		clk = clock.Real()
	}
	holdTTL := cfg.HoldTTL
	if holdTTL <= 0 {
		holdTTL = DefaultHoldTTL
	}
	retryAfter := cfg.RetryAfter
	if retryAfter <= 0 {
		retryAfter = DefaultRetryAfter
	}
	sweep := cfg.SweepInterval
	if sweep <= 0 {
		sweep = time.Second
	}
	return &DefaultCoordinator{
		pending:       cfg.Pending,
		mesh:          cfg.Mesh,
		scheduler:     cfg.Scheduler,
		router:        cfg.Router,
		clk:           clk,
		holdTTL:       holdTTL,
		retryAfter:    retryAfter,
		sweepInterval: sweep,
		onWakeFailed:  cfg.OnWakeFailed,
		inFlight:      make(map[ids.SandboxID]*wakeCall),
	}
}

// PendingWakes returns the number of currently in-flight sandbox wake operations.
func (c *DefaultCoordinator) PendingWakes() int {
	return int(c.activeCount.Load())
}

// Intercept implements signal.Interceptor. When env targets a suspended or waking
// sandbox node whose intent is Active, it holds the envelope, flips presence to
// waking, launches a singleflight scheduler.Ensure, and returns DecisionHold.
func (c *DefaultCoordinator) Intercept(ctx context.Context, env signal.Envelope, target mesh.Node) (signal.Verdict, error) {
	if target.Presence == mesh.PresenceOnline {
		return signal.Verdict{Decision: signal.DecisionDeliver}, nil
	}
	if target.SandboxRef == nil {
		return signal.Verdict{Decision: signal.DecisionDeliver}, nil
	}
	if target.Presence != mesh.PresenceSuspended && target.Presence != mesh.PresenceWaking {
		return signal.Verdict{Decision: signal.DecisionDeliver}, nil
	}

	if target.SandboxRef.Intent != mesh.IntentActive {
		c.sendClose(ctx, env.From, target.Key, ReasonIntentNotActive)
		return signal.Verdict{
			Decision: signal.DecisionReject,
			Reason:   ReasonIntentNotActive,
		}, nil
	}

	now := c.clk.Now().UTC()
	p := Pending{
		Env:       env,
		HeldAt:    now,
		ExpiresAt: now.Add(c.holdTTL),
		PrevBoot:  target.BootID,
	}
	if err := c.pending.Hold(ctx, target.Key, p); err != nil {
		return signal.Verdict{}, err
	}

	if target.Presence == mesh.PresenceSuspended && c.mesh != nil {
		_ = c.mesh.SetPresence(ctx, target.Key, mesh.PresenceWaking)
	}

	// Trigger singleflight background wake.
	c.triggerAsyncWake(target.Key, target.SandboxRef.SandboxID)

	return signal.Verdict{
		Decision:   signal.DecisionHold,
		RetryAfter: c.retryAfter,
	}, nil
}

// WakeSandbox synchronously wakes sandboxID (coalescing concurrent callers via
// singleflight) and returns the ready Placement. Used by the data-plane proxy
// so the first HTTP/WS request to a suspended sandbox succeeds seamlessly.
func (c *DefaultCoordinator) WakeSandbox(ctx context.Context, sandboxID ids.SandboxID) (scheduler.Placement, error) {
	c.mu.Lock()
	if call, ok := c.inFlight[sandboxID]; ok {
		c.mu.Unlock()
		select {
		case <-call.done:
			return call.placement, call.err
		case <-ctx.Done():
			return scheduler.Placement{}, ctx.Err()
		}
	}
	call := &wakeCall{done: make(chan struct{})}
	c.inFlight[sandboxID] = call
	c.activeCount.Add(1)
	c.mu.Unlock()

	go func() {
		defer func() {
			c.mu.Lock()
			delete(c.inFlight, sandboxID)
			c.mu.Unlock()
			c.activeCount.Add(-1)
			close(call.done)
		}()
		wakeCtx, cancel := context.WithTimeout(context.Background(), c.holdTTL)
		defer cancel()
		call.placement, call.err = c.scheduler.Ensure(wakeCtx, sandboxID)
	}()

	select {
	case <-call.done:
		return call.placement, call.err
	case <-ctx.Done():
		return scheduler.Placement{}, ctx.Err()
	}
}

func (c *DefaultCoordinator) triggerAsyncWake(targetKey ids.NodeKey, sandboxID ids.SandboxID) {
	c.mu.Lock()
	if _, ok := c.inFlight[sandboxID]; ok {
		c.mu.Unlock()
		return
	}
	call := &wakeCall{done: make(chan struct{})}
	c.inFlight[sandboxID] = call
	c.activeCount.Add(1)
	c.mu.Unlock()

	go func() {
		defer func() {
			c.mu.Lock()
			delete(c.inFlight, sandboxID)
			c.mu.Unlock()
			c.activeCount.Add(-1)
			close(call.done)
		}()

		wakeCtx, cancel := context.WithTimeout(context.Background(), c.holdTTL)
		defer cancel()

		pl, err := c.scheduler.Ensure(wakeCtx, sandboxID)
		call.placement = pl
		call.err = err
		if err != nil {
			reason := classifyWakeError(err)
			c.failPending(wakeCtx, targetKey, sandboxID, reason)
		}
	}()
}

// OnReady handles a mesh.ReadyEvent by taking held envelopes for ev.Key, rebinding
// each envelope to the new boot id (rejecting stale PrevBoot), and delivering them.
func (c *DefaultCoordinator) OnReady(ctx context.Context, ev mesh.ReadyEvent) error {
	held, err := c.pending.Take(ctx, ev.Key)
	if err != nil || len(held) == 0 {
		return err
	}
	now := c.clk.Now().UTC()
	for _, p := range held {
		if !now.Before(p.ExpiresAt) {
			c.sendClose(ctx, p.Env.From, ev.Key, ReasonWakeTimeout)
			continue
		}
		if p.PrevBoot != "" && ev.BootID == p.PrevBoot {
			// Still the previous boot generation; re-hold until the new instance registers.
			_ = c.pending.Hold(ctx, ev.Key, p)
			continue
		}
		p.Env.TargetBootID = ev.BootID
		if err := c.router.Deliver(ctx, p.Env); err != nil {
			c.sendClose(ctx, p.Env.From, ev.Key, ReasonEnsureFailed)
		}
	}
	return nil
}

// Run consumes mesh.ReadyEvents and expires timed-out held envelopes until ctx is done.
func (c *DefaultCoordinator) Run(ctx context.Context) error {
	ticker := c.clk.NewTicker(c.sweepInterval)
	defer ticker.Stop()

	var readyCh <-chan mesh.ReadyEvent
	if c.mesh != nil {
		readyCh = c.mesh.ReadyEvents()
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-readyCh:
			if !ok {
				readyCh = nil
				continue
			}
			_ = c.OnReady(ctx, ev)
		case <-ticker.C():
			c.SweepExpired(ctx)
		}
	}
}

// SweepExpired checks PendingStore for timed-out held envelopes and sends close
// events with ReasonWakeTimeout to their initiators.
func (c *DefaultCoordinator) SweepExpired(ctx context.Context) {
	now := c.clk.Now().UTC()
	expired, err := c.pending.Expired(ctx, now)
	if err != nil || len(expired) == 0 {
		return
	}
	resetNodes := make(map[ids.NodeKey]struct{})
	for _, p := range expired {
		c.sendClose(ctx, p.Env.From, p.Env.To, ReasonWakeTimeout)
		resetNodes[p.Env.To] = struct{}{}
	}
	for nk := range resetNodes {
		if c.mesh != nil {
			if node, err := c.mesh.Get(ctx, nk); err == nil && node.Presence == mesh.PresenceWaking {
				_ = c.mesh.SetPresence(ctx, nk, mesh.PresenceSuspended)
			}
		}
		if c.onWakeFailed != nil {
			c.onWakeFailed(ctx, nk, ids.SandboxID(nk.NodeID), ReasonWakeTimeout)
		}
	}
}

func (c *DefaultCoordinator) failPending(ctx context.Context, targetKey ids.NodeKey, sandboxID ids.SandboxID, reason string) {
	if c.mesh != nil {
		if node, err := c.mesh.Get(ctx, targetKey); err == nil && node.Presence == mesh.PresenceWaking {
			next := mesh.PresenceSuspended
			if reason == ReasonIntentNotActive {
				next = mesh.PresenceOffline
			}
			_ = c.mesh.SetPresence(ctx, targetKey, next)
		}
	}
	held, err := c.pending.Take(ctx, targetKey)
	if err == nil {
		for _, p := range held {
			c.sendClose(ctx, p.Env.From, targetKey, reason)
		}
	}
	if c.onWakeFailed != nil {
		c.onWakeFailed(ctx, targetKey, sandboxID, reason)
	}
}

func (c *DefaultCoordinator) sendClose(ctx context.Context, initiator, target ids.NodeKey, reason string) {
	if c.router == nil {
		return
	}
	payload, _ := json.Marshal(map[string]string{
		"target_terminal_id": string(target.NodeID),
		"reason":             reason,
	})
	_ = c.router.Deliver(ctx, signal.Envelope{
		From:      target,
		To:        initiator,
		Kind:      "close",
		Payload:   payload,
		CreatedAt: c.clk.Now().UTC(),
	})
}

func classifyWakeError(err error) string {
	switch {
	case errors.Is(err, scheduler.ErrNoCapacity):
		return ReasonNoCapacity
	case errors.Is(err, scheduler.ErrRevoked):
		return ReasonIntentNotActive
	case errors.Is(err, context.DeadlineExceeded):
		return ReasonWakeTimeout
	default:
		return ReasonEnsureFailed
	}
}
