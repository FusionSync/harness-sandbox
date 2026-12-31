package scheduler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/lease"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

// StateChangeHook notifies listeners (e.g. webhook) on sandbox state transitions.
type StateChangeHook func(ctx context.Context, intent Intent, state supervisorv1.SlotState, pl *Placement)

// RevokeHook is invoked synchronously before/during Revoke so data-plane proxies
// can immediately sever live HTTP/WS connections (<2s target).
type RevokeHook func(sandboxID ids.SandboxID)

// RevokeNodeHook is invoked during Revoke with the sandbox's associated MeshNode key
// so associated grants and signaling channels are cleaned up cleanly.
type RevokeNodeHook func(ctx context.Context, nodeKey ids.NodeKey)

// Deps are the dependencies of DefaultScheduler.
type Deps struct {
	Repo          IntentRepository
	Leases        lease.Store
	Backends      map[BackendKind]RuntimeBackend
	Mesh          mesh.Registry
	Clock         clock.Clock
	LeaseTTL      time.Duration
	OnStateChange StateChangeHook
	OnRevoke      RevokeHook
	OnRevokeNode  RevokeNodeHook
}

// DefaultScheduler implements Scheduler with single-writer leases, monotonic
// fencing epochs, bin-packing placement, and sandbox MeshNode synchronization.
type DefaultScheduler struct {
	repo          IntentRepository
	leases        lease.Store
	backends      map[BackendKind]RuntimeBackend
	mesh          mesh.Registry
	clk           clock.Clock
	leaseTTL      time.Duration
	onStateChange StateChangeHook
	onRevoke      RevokeHook
	onRevokeNode  RevokeNodeHook

	mu       sync.Mutex
	inFlight map[ids.SandboxID]*sync.Mutex
}

// NewScheduler constructs a DefaultScheduler.
func NewScheduler(deps Deps) *DefaultScheduler {
	clk := deps.Clock
	if clk == nil {
		clk = clock.Real()
	}
	ttl := deps.LeaseTTL
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	backends := make(map[BackendKind]RuntimeBackend, len(deps.Backends))
	for k, v := range deps.Backends {
		backends[k] = v
	}
	return &DefaultScheduler{
		repo:          deps.Repo,
		leases:        deps.Leases,
		backends:      backends,
		mesh:          deps.Mesh,
		clk:           clk,
		leaseTTL:      ttl,
		onStateChange: deps.OnStateChange,
		onRevoke:      deps.OnRevoke,
		onRevokeNode:  deps.OnRevokeNode,
		inFlight:      make(map[ids.SandboxID]*sync.Mutex),
	}
}

// SetOnRevoke installs or updates the data-plane disconnect hook invoked on Revoke.
func (s *DefaultScheduler) SetOnRevoke(fn RevokeHook) {
	s.mu.Lock()
	s.onRevoke = fn
	s.mu.Unlock()
}

// SetOnRevokeNode installs or updates the node/grant cleanup hook invoked on Revoke.
func (s *DefaultScheduler) SetOnRevokeNode(fn RevokeNodeHook) {
	s.mu.Lock()
	s.onRevokeNode = fn
	s.mu.Unlock()
}

// Upsert stores or updates a SandboxIntent and reconciles its MeshNode record
// (and immediate Stop/Revoke transitions when Desired changes).
func (s *DefaultScheduler) Upsert(ctx context.Context, in Intent) (Intent, error) {
	if err := ids.ValidateSandboxID(in.SandboxID); err != nil {
		return Intent{}, err
	}
	if err := ids.ValidateOwner(in.Owner); err != nil {
		return Intent{}, err
	}
	if in.Backend == "" {
		in.Backend = BackendSharedPool
	}
	if in.Mode == "" {
		in.Mode = supervisorv1.ModeCloudHost
	}
	if in.Desired == "" {
		in.Desired = DesiredActive
	}
	in.UpdatedAt = s.clk.Now().UTC()

	saved, err := s.repo.PutIntent(ctx, in)
	if err != nil {
		return Intent{}, err
	}

	s.syncMeshNode(ctx, saved, "")

	switch saved.Desired {
	case DesiredRevoked:
		_ = s.Revoke(ctx, saved.SandboxID)
	case DesiredStopped:
		_ = s.Stop(ctx, saved.SandboxID)
	}
	return saved, nil
}

// Ensure guarantees sandbox id is placed on a healthy supervisor with a valid
// single-writer lease and strictly monotonic fencing epoch.
func (s *DefaultScheduler) Ensure(ctx context.Context, id ids.SandboxID) (Placement, error) {
	sbMu := s.sandboxMutex(id)
	sbMu.Lock()
	defer sbMu.Unlock()

	intent, err := s.repo.GetIntent(ctx, id)
	if err != nil {
		return Placement{}, err
	}
	if intent.Desired == DesiredRevoked {
		return Placement{}, ErrRevoked
	}
	backend, err := s.backendFor(intent.Backend)
	if err != nil {
		return Placement{}, err
	}

	leaseKey := sandboxLeaseKey(id)

	// Fast path: check if an existing placement + unexpired lease is still live and healthy.
	if pl, ok, err := s.repo.GetPlacement(ctx, id); err == nil && ok {
		if curLease, hasLease, lerr := s.leases.Get(ctx, leaseKey); lerr == nil && hasLease && curLease.Epoch == pl.Epoch {
			if st, serr := backend.Status(ctx, pl); serr == nil && (st.State == supervisorv1.SlotReady || st.State == supervisorv1.SlotBusy) {
				_, _ = s.leases.Renew(ctx, curLease, s.leaseTTL)
				return pl, nil
			}
			// Existing placement died or pod disappeared -> release old lease before drifting!
			_ = s.leases.Release(ctx, curLease)
		}
		_ = s.repo.DeletePlacement(ctx, id)
	}

	// Acquire a fresh single-writer lease with strictly monotonic fencing epoch.
	holder := newLeaseHolder(id)
	l, err := s.leases.Acquire(ctx, leaseKey, holder, s.leaseTTL)
	if errors.Is(err, lease.ErrHeld) {
		// If lease is still held by a stale holder whose placement is gone, preempt cleanly.
		if ps, ok := s.leases.(lease.PreemptingStore); ok {
			l, err = ps.Preempt(ctx, leaseKey, holder, s.leaseTTL)
		}
	}
	if err != nil {
		return Placement{}, fmt.Errorf("scheduler: acquire lease for %s: %w", id, err)
	}

	pl, err := backend.Ensure(ctx, intent, l)
	if err != nil {
		_ = s.leases.Release(ctx, l)
		return Placement{}, err
	}

	if err := s.repo.PutPlacement(ctx, pl); err != nil {
		_ = backend.Revoke(ctx, pl)
		_ = s.leases.Release(ctx, l)
		return Placement{}, err
	}

	// Synchronize MeshNode presence: preserve waking if wake.Coordinator is waiting on mesh.Ready.
	if s.mesh != nil {
		nodeKey := s.resolveNodeKey(ctx, intent)
		if cur, err := s.mesh.Get(ctx, nodeKey); err == nil {
			if cur.Presence != mesh.PresenceWaking {
				_ = s.mesh.SetPresence(ctx, nodeKey, mesh.PresenceOnline)
			}
		} else {
			s.syncMeshNode(ctx, intent, mesh.PresenceOnline)
		}
	}
	s.emitState(ctx, intent, supervisorv1.SlotReady, &pl)
	return pl, nil
}

// Suspend drains the running sandbox, releases its lease, and transitions its
// MeshNode presence to `suspended` (keeping it visible in device lists).
func (s *DefaultScheduler) Suspend(ctx context.Context, id ids.SandboxID) error {
	sbMu := s.sandboxMutex(id)
	sbMu.Lock()
	defer sbMu.Unlock()

	intent, err := s.repo.GetIntent(ctx, id)
	if err != nil {
		return err
	}
	backend, err := s.backendFor(intent.Backend)
	if err != nil {
		return err
	}

	if pl, ok, err := s.repo.GetPlacement(ctx, id); err == nil && ok {
		_ = backend.Drain(ctx, pl, 30*time.Second)
		_ = s.repo.DeletePlacement(ctx, id)
	}
	s.releaseLease(ctx, id)
	s.syncMeshNode(ctx, intent, mesh.PresenceSuspended)
	s.emitState(ctx, intent, supervisorv1.SlotFree, nil)
	return nil
}

// Stop stops the sandbox, marks intent DesiredStopped, releases its lease, and
// transitions its MeshNode presence to `offline`.
func (s *DefaultScheduler) Stop(ctx context.Context, id ids.SandboxID) error {
	sbMu := s.sandboxMutex(id)
	sbMu.Lock()
	defer sbMu.Unlock()

	intent, err := s.repo.GetIntent(ctx, id)
	if err != nil {
		return err
	}
	intent.Desired = DesiredStopped
	intent.UpdatedAt = s.clk.Now().UTC()
	intent, _ = s.repo.PutIntent(ctx, intent)

	if backend, err := s.backendFor(intent.Backend); err == nil {
		if pl, ok, err := s.repo.GetPlacement(ctx, id); err == nil && ok {
			_ = backend.Drain(ctx, pl, 15*time.Second)
			_ = s.repo.DeletePlacement(ctx, id)
		}
	}
	s.releaseLease(ctx, id)
	s.syncMeshNode(ctx, intent, mesh.PresenceOffline)
	s.emitState(ctx, intent, supervisorv1.SlotFree, nil)
	return nil
}

// Revoke forcibly terminates the sandbox (<2s), severs live proxy streams,
// marks intent DesiredRevoked, and releases its lease.
func (s *DefaultScheduler) Revoke(ctx context.Context, id ids.SandboxID) error {
	sbMu := s.sandboxMutex(id)
	sbMu.Lock()
	defer sbMu.Unlock()

	s.mu.Lock()
	revokeHook := s.onRevoke
	s.mu.Unlock()
	if revokeHook != nil {
		revokeHook(id)
	}

	intent, err := s.repo.GetIntent(ctx, id)
	if err != nil {
		return err
	}
	intent.Desired = DesiredRevoked
	intent.UpdatedAt = s.clk.Now().UTC()
	intent, _ = s.repo.PutIntent(ctx, intent)

	if backend, err := s.backendFor(intent.Backend); err == nil {
		if pl, ok, err := s.repo.GetPlacement(ctx, id); err == nil && ok {
			if rerr := backend.Revoke(ctx, pl); rerr != nil {
				// Best-effort cleanup even if supervisor already dropped slot.
			}
			_ = s.repo.DeletePlacement(ctx, id)
		}
	}
	s.releaseLease(ctx, id)
	nodeKey := s.resolveNodeKey(ctx, intent)
	s.syncMeshNode(ctx, intent, mesh.PresenceOffline)

	s.mu.Lock()
	revokeNodeHook := s.onRevokeNode
	s.mu.Unlock()
	if revokeNodeHook != nil {
		revokeNodeHook(ctx, nodeKey)
	}

	s.emitState(ctx, intent, supervisorv1.SlotRevoking, nil)
	return nil
}

// Status returns the merged observed state of sandbox id.
func (s *DefaultScheduler) Status(ctx context.Context, id ids.SandboxID) (Observed, error) {
	if _, err := s.repo.GetIntent(ctx, id); err != nil {
		return Observed{}, err
	}
	pl, ok, err := s.repo.GetPlacement(ctx, id)
	if err != nil {
		return Observed{}, err
	}
	if !ok {
		return Observed{
			SandboxID:  id,
			State:      supervisorv1.SlotFree,
			LastSeenAt: s.clk.Now().UTC(),
		}, nil
	}
	state := supervisorv1.SlotReady
	if intent, err := s.repo.GetIntent(ctx, id); err == nil {
		if backend, berr := s.backendFor(intent.Backend); berr == nil {
			if st, serr := backend.Status(ctx, pl); serr == nil {
				state = st.State
			}
		}
	}
	plCopy := pl
	return Observed{
		SandboxID:  id,
		State:      state,
		Placement:  &plCopy,
		LastSeenAt: s.clk.Now().UTC(),
	}, nil
}

// Snapshot aggregates live PodCapacity samples across all configured backends.
func (s *DefaultScheduler) Snapshot(ctx context.Context) ([]PodCapacity, error) {
	var all []PodCapacity
	for _, b := range s.backends {
		caps, err := b.Capacities(ctx)
		if err != nil {
			return nil, err
		}
		all = append(all, caps...)
	}
	return all, nil
}

// GetIntent returns the stored Intent for id.
func (s *DefaultScheduler) GetIntent(ctx context.Context, id ids.SandboxID) (Intent, error) {
	return s.repo.GetIntent(ctx, id)
}

// ListIntents returns paginated intents, optionally filtered by owner.
func (s *DefaultScheduler) ListIntents(ctx context.Context, owner *ids.Owner, cursor string, limit int) ([]Intent, string, error) {
	return s.repo.ListIntents(ctx, owner, cursor, limit)
}

// GetPlacement returns the active Placement for id if its lease is still valid.
func (s *DefaultScheduler) GetPlacement(ctx context.Context, id ids.SandboxID) (Placement, bool, error) {
	pl, ok, err := s.repo.GetPlacement(ctx, id)
	if err != nil || !ok {
		return Placement{}, false, err
	}
	curLease, hasLease, lerr := s.leases.Get(ctx, sandboxLeaseKey(id))
	if lerr != nil || !hasLease || curLease.Epoch != pl.Epoch {
		return Placement{}, false, nil
	}
	return pl, true, nil
}

func (s *DefaultScheduler) releaseLease(ctx context.Context, id ids.SandboxID) {
	key := sandboxLeaseKey(id)
	if l, ok, err := s.leases.Get(ctx, key); err == nil && ok {
		_ = s.leases.Release(ctx, l)
	}
}

func (s *DefaultScheduler) backendFor(kind BackendKind) (RuntimeBackend, error) {
	if kind == "" {
		kind = BackendSharedPool
	}
	b, ok := s.backends[kind]
	if !ok {
		return nil, fmt.Errorf("scheduler: backend %q not configured", kind)
	}
	return b, nil
}

func (s *DefaultScheduler) sandboxMutex(id ids.SandboxID) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.inFlight[id]
	if !ok {
		m = &sync.Mutex{}
		s.inFlight[id] = m
	}
	return m
}

func (s *DefaultScheduler) resolveNodeKey(ctx context.Context, in Intent) ids.NodeKey {
	if in.NodeID != "" {
		return ids.NodeKey{Owner: in.Owner, NodeID: in.NodeID}
	}
	if s.mesh != nil {
		if dr, ok := s.mesh.(interface {
			FindBySandboxID(ctx context.Context, owner ids.Owner, sandboxID ids.SandboxID) (mesh.Node, bool, error)
		}); ok {
			if found, ok, err := dr.FindBySandboxID(ctx, in.Owner, in.SandboxID); err == nil && ok {
				return found.Key
			}
		}
	}
	return ids.NodeKey{Owner: in.Owner, NodeID: ids.NodeID(in.SandboxID)}
}

func (s *DefaultScheduler) syncMeshNode(ctx context.Context, in Intent, presence mesh.Presence) {
	if s.mesh == nil {
		return
	}
	upserter, ok := s.mesh.(interface {
		UpsertSandboxNode(ctx context.Context, node mesh.Node) error
	})
	if !ok {
		return
	}
	kind := mesh.KindCloudSandbox
	if in.Mode == supervisorv1.ModeAutonomousAgent || in.Backend == BackendAgentSandbox {
		kind = mesh.KindAgentSandbox
	}
	nodeKey := s.resolveNodeKey(ctx, in)
	if presence == "" {
		if existing, err := s.mesh.Get(ctx, nodeKey); err == nil {
			presence = existing.Presence
		} else if in.Desired == DesiredActive {
			presence = mesh.PresenceSuspended
		} else {
			presence = mesh.PresenceOffline
		}
	}
	extID := in.ExternalID
	if extID == "" {
		extID = ids.ExternalID(in.SandboxID)
	}
	_ = upserter.UpsertSandboxNode(ctx, mesh.Node{
		Key:               nodeKey,
		ExternalID:        extID,
		Kind:              kind,
		DisplayName:       string(in.SandboxID),
		Labels:            in.Labels,
		AllowRemoteAccess: true,
		Presence:          presence,
		SandboxRef: &mesh.SandboxRef{
			SandboxID: in.SandboxID,
			Pool:      string(in.Backend),
			Intent:    mesh.SandboxIntent(in.Desired),
		},
	})
}

func (s *DefaultScheduler) emitState(ctx context.Context, in Intent, st supervisorv1.SlotState, pl *Placement) {
	if s.onStateChange != nil {
		s.onStateChange(ctx, in, st, pl)
	}
}

func sandboxLeaseKey(id ids.SandboxID) string {
	return "sandbox:" + string(id)
}

func newLeaseHolder(id ids.SandboxID) string {
	buf := make([]byte, 6)
	_, _ = rand.Read(buf)
	return fmt.Sprintf("ctl-%s-%s", id, hex.EncodeToString(buf))
}
