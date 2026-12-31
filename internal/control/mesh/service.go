package mesh

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/lease"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

// Default timing parameters for MeshNode presence and challenges.
const (
	DefaultChallengeTTL      = 2 * time.Minute
	DefaultHeartbeatInterval = 60 * time.Second
	DefaultPresenceTTL       = 3 * DefaultHeartbeatInterval
)

// SharedNodeLister allows List(IncludeShared: true) to include nodes granted to
// the caller without importing internal/control/grant (preserves R4 layering).
type SharedNodeLister interface {
	SharedNodesFor(ctx context.Context, grantee ids.Owner) ([]ids.NodeKey, error)
}

// StateHook is invoked asynchronously/synchronously on node online/offline transitions.
type StateHook func(ctx context.Context, node Node, prevPresence Presence)

// ServiceOption customizes DefaultRegistry.
type ServiceOption func(*DefaultRegistry)

// WithClock injects a clock.Clock.
func WithClock(clk clock.Clock) ServiceOption {
	return func(r *DefaultRegistry) {
		if clk != nil {
			r.clk = clk
		}
	}
}

// WithVerifier injects a custom ProofVerifier.
func WithVerifier(v ProofVerifier) ServiceOption {
	return func(r *DefaultRegistry) {
		if v != nil {
			r.verifier = v
		}
	}
}

// WithHeartbeatInterval sets the server-instructed heartbeat interval and presence TTL.
func WithHeartbeatInterval(interval, presenceTTL time.Duration) ServiceOption {
	return func(r *DefaultRegistry) {
		if interval > 0 {
			r.heartbeatInterval = interval
		}
		if presenceTTL > 0 {
			r.presenceTTL = presenceTTL
		}
	}
}

// WithSharedNodeLister attaches a cross-user share resolver.
func WithSharedNodeLister(l SharedNodeLister) ServiceOption {
	return func(r *DefaultRegistry) {
		r.sharedLister = l
	}
}

// WithStateHook registers a callback for presence transitions (e.g. webhook emission).
func WithStateHook(fn StateHook) ServiceOption {
	return func(r *DefaultRegistry) {
		r.onStateChange = fn
	}
}

type pendingChallenge struct {
	nonce     []byte
	expiresAt time.Time
}

// DefaultRegistry implements Registry for all four MeshNode kinds
// (desktop | byo_server | cloud_sandbox | agent_sandbox).
type DefaultRegistry struct {
	repo              Repository
	presence          PresenceStore
	locker            lease.Locker
	verifier          ProofVerifier
	clk               clock.Clock
	challengeTTL      time.Duration
	heartbeatInterval time.Duration
	presenceTTL       time.Duration
	sharedLister      SharedNodeLister
	onStateChange     StateHook

	mu         sync.Mutex
	challenges map[ids.NodeKey][]pendingChallenge
	readyCh    chan ReadyEvent
}

// NewRegistry creates a DefaultRegistry backed by repo, presence store, and locker.
func NewRegistry(repo Repository, presence PresenceStore, locker lease.Locker, opts ...ServiceOption) *DefaultRegistry {
	r := &DefaultRegistry{
		repo:              repo,
		presence:          presence,
		locker:            locker,
		verifier:          NewProofVerifier(),
		clk:               clock.Real(),
		challengeTTL:      DefaultChallengeTTL,
		heartbeatInterval: DefaultHeartbeatInterval,
		presenceTTL:       DefaultPresenceTTL,
		challenges:        make(map[ids.NodeKey][]pendingChallenge),
		readyCh:           make(chan ReadyEvent, 128),
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// ReadyEvents returns the channel emitting ReadyEvent after Ready calls.
func (r *DefaultRegistry) ReadyEvents() <-chan ReadyEvent {
	return r.readyCh
}

// HeartbeatInterval returns the configured heartbeat interval.
func (r *DefaultRegistry) HeartbeatInterval() time.Duration {
	return r.heartbeatInterval
}

// Challenge issues a cryptographically random one-time nonce for key-possession proof.
func (r *DefaultRegistry) Challenge(ctx context.Context, p auth.Principal, node ids.NodeID) (Challenge, error) {
	if err := ids.ValidateNodeID(node); err != nil {
		return Challenge{}, err
	}
	key := ids.NodeKey{Owner: p.Owner(), NodeID: node}
	if err := ids.ValidateNodeKey(key); err != nil {
		return Challenge{}, ErrScopeViolation
	}

	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return Challenge{}, fmt.Errorf("mesh: generate challenge nonce: %w", err)
	}
	now := r.clk.Now().UTC()
	exp := now.Add(r.challengeTTL)

	r.mu.Lock()
	r.pruneChallengesLocked(key, now)
	r.challenges[key] = append(r.challenges[key], pendingChallenge{nonce: nonce, expiresAt: exp})
	r.mu.Unlock()

	cp := make([]byte, len(nonce))
	copy(cp, nonce)
	return Challenge{Nonce: cp, ExpiresAt: exp}, nil
}

// Register verifies the signed challenge nonce and registers or re-registers a MeshNode.
func (r *DefaultRegistry) Register(ctx context.Context, p auth.Principal, in RegisterInput) (Node, error) {
	if err := ids.ValidateNodeID(in.NodeID); err != nil {
		return Node{}, err
	}
	key := ids.NodeKey{Owner: p.Owner(), NodeID: in.NodeID}
	if err := ids.ValidateNodeKey(key); err != nil {
		return Node{}, ErrScopeViolation
	}
	if in.BootID == "" {
		return Node{}, fmt.Errorf("mesh: boot_id is required")
	}

	unlock, err := r.lockNode(ctx, key)
	if err != nil {
		return Node{}, err
	}
	defer func() { _ = unlock(ctx) }()

	// Consume challenge nonce and verify cryptographic proof of key possession.
	if !r.consumeChallenge(key, in.Nonce) {
		return Node{}, ErrBadProof
	}
	if err := r.verifier.Verify(in.PublicKey, in.Nonce, in.Signature); err != nil {
		return Node{}, ErrBadProof
	}

	now := r.clk.Now().UTC()
	var prevPresence Presence
	existing, err := r.repo.Get(ctx, key)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Node{}, err
	}

	kind := in.Kind
	if kind == "" {
		if err == nil && existing.Kind != "" {
			kind = existing.Kind
		} else {
			kind = KindDesktop
		}
	}
	if !isValidKind(kind) {
		return Node{}, fmt.Errorf("mesh: unsupported node kind %q", kind)
	}

	node := Node{
		Key:               key,
		DeviceNetID:       in.DeviceNetID,
		PublicKey:         append([]byte(nil), in.PublicKey...),
		Kind:              kind,
		DisplayName:       in.DisplayName,
		Hostname:          in.Hostname,
		Capabilities:      append([]string(nil), in.Capabilities...),
		Endpoints:         append([]string(nil), in.Endpoints...),
		AllowRemoteAccess: true,
		Presence:          PresenceOnline,
		BootID:            in.BootID,
		ConfigVersion:     1,
		LastSeenAt:        now,
		LeaseExpiresAt:    now.Add(r.presenceTTL),
	}

	if err == nil {
		prevPresence = existing.Presence
		node.ConfigVersion = existing.ConfigVersion + 1
		node.AllowRemoteAccess = existing.AllowRemoteAccess
		if node.DisplayName == "" {
			node.DisplayName = existing.DisplayName
		}
		if node.Hostname == "" {
			node.Hostname = existing.Hostname
		}
		if len(node.Capabilities) == 0 {
			node.Capabilities = existing.Capabilities
		}
		if existing.SandboxRef != nil {
			cp := *existing.SandboxRef
			node.SandboxRef = &cp
		}
	}

	if err := r.repo.Put(ctx, node); err != nil {
		return Node{}, err
	}
	if r.presence != nil {
		if err := r.presence.Touch(ctx, key, node.BootID, r.presenceTTL); err != nil {
			return Node{}, err
		}
		_ = r.presence.Set(ctx, key, PresenceOnline)
	}
	r.notifyState(ctx, node, prevPresence)
	return node, nil
}

// ReportRegister handles legacy `/terminal/report/register` bootstrapping (assigns
// or rebinds a terminal_id with boot_id without requiring DeviceNet key proof yet).
func (r *DefaultRegistry) ReportRegister(ctx context.Context, p auth.Principal, bootID ids.BootID, hostname string) (Node, time.Duration, error) {
	if bootID == "" {
		return Node{}, 0, fmt.Errorf("mesh: boot_id is required")
	}
	owner := p.Owner()
	if err := ids.ValidateOwner(owner); err != nil {
		return Node{}, 0, ErrScopeViolation
	}

	// Reuse existing terminal with matching hostname for this owner if present, else generate one.
	var nodeID ids.NodeID
	existingList, err := r.repo.List(ctx, owner, ListFilter{})
	if err == nil && hostname != "" {
		for _, n := range existingList {
			if n.Hostname == hostname && (n.Kind == KindDesktop || n.Kind == KindBYOServer) {
				nodeID = n.Key.NodeID
				break
			}
		}
	}
	if nodeID == "" {
		raw := make([]byte, 8)
		_, _ = rand.Read(raw)
		nodeID = ids.NodeID("term_" + hex.EncodeToString(raw))
	}

	key := ids.NodeKey{Owner: owner, NodeID: nodeID}
	unlock, err := r.lockNode(ctx, key)
	if err != nil {
		return Node{}, 0, err
	}
	defer func() { _ = unlock(ctx) }()

	now := r.clk.Now().UTC()
	var prevPresence Presence
	node, err := r.repo.Get(ctx, key)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			return Node{}, 0, err
		}
		node = Node{
			Key:               key,
			Kind:              KindDesktop,
			Hostname:          hostname,
			DisplayName:       hostname,
			AllowRemoteAccess: true,
			ConfigVersion:     1,
		}
	} else {
		prevPresence = node.Presence
		node.ConfigVersion++
		if hostname != "" {
			node.Hostname = hostname
		}
	}
	node.BootID = bootID
	node.Presence = PresenceOnline
	node.LastSeenAt = now
	node.LeaseExpiresAt = now.Add(r.presenceTTL)

	if err := r.repo.Put(ctx, node); err != nil {
		return Node{}, 0, err
	}
	if r.presence != nil {
		_ = r.presence.Touch(ctx, key, bootID, r.presenceTTL)
		_ = r.presence.Set(ctx, key, PresenceOnline)
	}
	r.notifyState(ctx, node, prevPresence)
	return node, r.heartbeatInterval, nil
}

// UpdateEndpoints updates observed network endpoints for a node, enforcing boot generation.
func (r *DefaultRegistry) UpdateEndpoints(ctx context.Context, p auth.Principal, nodeID ids.NodeID, boot ids.BootID, endpoints []string) error {
	key := ids.NodeKey{Owner: p.Owner(), NodeID: nodeID}
	unlock, err := r.lockNode(ctx, key)
	if err != nil {
		return err
	}
	defer func() { _ = unlock(ctx) }()

	node, err := r.repo.Get(ctx, key)
	if err != nil {
		return err
	}
	if boot != "" && node.BootID != "" && node.BootID != boot {
		return ErrStaleBoot
	}
	node.Endpoints = append([]string(nil), endpoints...)
	node.LastSeenAt = r.clk.Now().UTC()
	node.LeaseExpiresAt = node.LastSeenAt.Add(r.presenceTTL)
	if err := r.repo.Put(ctx, node); err != nil {
		return err
	}
	if r.presence != nil {
		_ = r.presence.Touch(ctx, key, node.BootID, r.presenceTTL)
	}
	return nil
}

// Ready marks a node ready for inbound connections and emits a ReadyEvent for wake listeners.
func (r *DefaultRegistry) Ready(ctx context.Context, p auth.Principal, nodeID ids.NodeID, boot ids.BootID) error {
	key := ids.NodeKey{Owner: p.Owner(), NodeID: nodeID}
	unlock, err := r.lockNode(ctx, key)
	if err != nil {
		return err
	}
	defer func() { _ = unlock(ctx) }()

	node, err := r.repo.Get(ctx, key)
	if err != nil {
		return err
	}
	if boot != "" && node.BootID != "" && node.BootID != boot {
		return ErrStaleBoot
	}
	if boot != "" && node.BootID == "" {
		node.BootID = boot
	}
	now := r.clk.Now().UTC()
	prev := node.Presence
	node.Presence = PresenceOnline
	node.LastSeenAt = now
	node.LeaseExpiresAt = now.Add(r.presenceTTL)
	if err := r.repo.Put(ctx, node); err != nil {
		return err
	}
	if r.presence != nil {
		_ = r.presence.Touch(ctx, key, node.BootID, r.presenceTTL)
		_ = r.presence.Set(ctx, key, PresenceOnline)
	}
	r.notifyState(ctx, node, prev)

	ev := ReadyEvent{Key: key, BootID: node.BootID, At: now}
	select {
	case r.readyCh <- ev:
	default:
	}
	return nil
}

// Heartbeat refreshes presence TTL and enforces boot-generation equality (ErrStaleBoot -> HTTP 409).
func (r *DefaultRegistry) Heartbeat(ctx context.Context, p auth.Principal, nodeID ids.NodeID, boot ids.BootID) (time.Duration, error) {
	key := ids.NodeKey{Owner: p.Owner(), NodeID: nodeID}
	unlock, err := r.lockNode(ctx, key)
	if err != nil {
		return 0, err
	}
	defer func() { _ = unlock(ctx) }()

	node, err := r.repo.Get(ctx, key)
	if err != nil {
		return 0, err
	}
	if boot != "" && node.BootID != "" && node.BootID != boot {
		return 0, ErrStaleBoot
	}
	now := r.clk.Now().UTC()
	prev := node.Presence
	node.Presence = PresenceOnline
	node.LastSeenAt = now
	node.LeaseExpiresAt = now.Add(r.presenceTTL)
	if err := r.repo.Put(ctx, node); err != nil {
		return 0, err
	}
	if r.presence != nil {
		_ = r.presence.Touch(ctx, key, node.BootID, r.presenceTTL)
		_ = r.presence.Set(ctx, key, PresenceOnline)
	}
	r.notifyState(ctx, node, prev)
	return r.heartbeatInterval, nil
}

// Close marks a node offline (or suspended for Active cloud_sandbox nodes).
func (r *DefaultRegistry) Close(ctx context.Context, p auth.Principal, nodeID ids.NodeID, boot ids.BootID) error {
	key := ids.NodeKey{Owner: p.Owner(), NodeID: nodeID}
	unlock, err := r.lockNode(ctx, key)
	if err != nil {
		return err
	}
	defer func() { _ = unlock(ctx) }()

	node, err := r.repo.Get(ctx, key)
	if err != nil {
		return err
	}
	if boot != "" && node.BootID != "" && node.BootID != boot {
		return ErrStaleBoot
	}
	prev := node.Presence
	targetPresence := PresenceOffline
	if isSandboxKind(node.Kind) && node.SandboxRef != nil && node.SandboxRef.Intent == IntentActive {
		targetPresence = PresenceSuspended
	}
	node.Presence = targetPresence
	node.LeaseExpiresAt = r.clk.Now().UTC()
	if err := r.repo.Put(ctx, node); err != nil {
		return err
	}
	if r.presence != nil {
		_ = r.presence.Set(ctx, key, targetPresence)
	}
	r.notifyState(ctx, node, prev)
	return nil
}

// CloseByBoot closes any node owned by p matching bootID (for /terminal/report/close).
func (r *DefaultRegistry) CloseByBoot(ctx context.Context, p auth.Principal, boot ids.BootID) error {
	nodes, err := r.repo.List(ctx, p.Owner(), ListFilter{})
	if err != nil {
		return err
	}
	for _, n := range nodes {
		if n.BootID == boot {
			if err := r.Close(ctx, p, n.Key.NodeID, boot); err != nil {
				return err
			}
		}
	}
	return nil
}

// Get retrieves a MeshNode by its primary key, reconciling expired presence on read.
func (r *DefaultRegistry) Get(ctx context.Context, key ids.NodeKey) (Node, error) {
	node, err := r.repo.Get(ctx, key)
	if err != nil {
		return Node{}, err
	}
	return r.reconcileNodePresence(ctx, node), nil
}

// List returns nodes owned by p (and optionally shared via grants), keeping suspended
// cloud_sandbox nodes visible with PresenceSuspended.
func (r *DefaultRegistry) List(ctx context.Context, p auth.Principal, f ListFilter) ([]Node, error) {
	owned, err := r.repo.List(ctx, p.Owner(), f)
	if err != nil {
		return nil, err
	}
	seen := make(map[ids.NodeKey]struct{}, len(owned))
	out := make([]Node, 0, len(owned))
	for _, n := range owned {
		n = r.reconcileNodePresence(ctx, n)
		if !matchesKinds(n.Kind, f.Kinds) {
			continue
		}
		seen[n.Key] = struct{}{}
		out = append(out, n)
	}

	if f.IncludeShared && r.sharedLister != nil {
		sharedKeys, err := r.sharedLister.SharedNodesFor(ctx, p.Owner())
		if err == nil {
			for _, sk := range sharedKeys {
				if _, exists := seen[sk]; exists {
					continue
				}
				n, err := r.repo.Get(ctx, sk)
				if err != nil {
					continue
				}
				n = r.reconcileNodePresence(ctx, n)
				if !matchesKinds(n.Kind, f.Kinds) {
					continue
				}
				seen[sk] = struct{}{}
				out = append(out, n)
			}
		}
	}
	return out, nil
}

// Update modifies allowRemoteAccess and/or displayName for a node owned by p.
func (r *DefaultRegistry) Update(ctx context.Context, p auth.Principal, nodeID ids.NodeID, allowRemote *bool, displayName *string) (Node, error) {
	key := ids.NodeKey{Owner: p.Owner(), NodeID: nodeID}
	unlock, err := r.lockNode(ctx, key)
	if err != nil {
		return Node{}, err
	}
	defer func() { _ = unlock(ctx) }()

	node, err := r.repo.Get(ctx, key)
	if err != nil {
		return Node{}, err
	}
	if allowRemote != nil {
		node.AllowRemoteAccess = *allowRemote
	}
	if displayName != nil {
		node.DisplayName = *displayName
	}
	node.ConfigVersion++
	if err := r.repo.Put(ctx, node); err != nil {
		return Node{}, err
	}
	return node, nil
}

// SetPresence updates a node's presence state directly (used by scheduler and wake).
func (r *DefaultRegistry) SetPresence(ctx context.Context, key ids.NodeKey, presence Presence) error {
	unlock, err := r.lockNode(ctx, key)
	if err != nil {
		return err
	}
	defer func() { _ = unlock(ctx) }()

	node, err := r.repo.Get(ctx, key)
	if err != nil {
		return err
	}
	prev := node.Presence
	node.Presence = presence
	if presence == PresenceOnline {
		now := r.clk.Now().UTC()
		node.LastSeenAt = now
		node.LeaseExpiresAt = now.Add(r.presenceTTL)
	}
	if err := r.repo.Put(ctx, node); err != nil {
		return err
	}
	if r.presence != nil {
		_ = r.presence.Set(ctx, key, presence)
	}
	r.notifyState(ctx, node, prev)
	return nil
}

// UpsertSandboxNode creates or updates a sandbox-kind MeshNode (cloud_sandbox | agent_sandbox)
// when an intent is created or updated by scheduler.
func (r *DefaultRegistry) UpsertSandboxNode(ctx context.Context, node Node) error {
	if err := ids.ValidateNodeKey(node.Key); err != nil {
		return err
	}
	unlock, err := r.lockNode(ctx, node.Key)
	if err != nil {
		return err
	}
	defer func() { _ = unlock(ctx) }()

	existing, err := r.repo.Get(ctx, node.Key)
	if err == nil {
		if node.DeviceNetID == "" {
			node.DeviceNetID = existing.DeviceNetID
		}
		if len(node.PublicKey) == 0 {
			node.PublicKey = existing.PublicKey
		}
		if node.DisplayName == "" {
			node.DisplayName = existing.DisplayName
		}
		if node.Hostname == "" {
			node.Hostname = existing.Hostname
		}
		if len(node.Endpoints) == 0 {
			node.Endpoints = existing.Endpoints
		}
		if node.BootID == "" {
			node.BootID = existing.BootID
		}
		if node.Presence == "" {
			node.Presence = existing.Presence
		}
		node.AllowRemoteAccess = existing.AllowRemoteAccess
		node.ConfigVersion = existing.ConfigVersion + 1
	} else if !errors.Is(err, ErrNotFound) {
		return err
	} else {
		if node.ConfigVersion == 0 {
			node.ConfigVersion = 1
		}
		node.AllowRemoteAccess = true
	}
	if err := r.repo.Put(ctx, node); err != nil {
		return err
	}
	if r.presence != nil && node.Presence != "" {
		_ = r.presence.Set(ctx, node.Key, node.Presence)
	}
	return nil
}

// ExpirePresence sweeps all nodes for an owner and transitions expired online leases:
// Active cloud_sandbox/agent_sandbox -> suspended (stays listed); desktop/byo_server -> offline.
func (r *DefaultRegistry) ExpirePresence(ctx context.Context, owner ids.Owner) (int, error) {
	nodes, err := r.repo.List(ctx, owner, ListFilter{})
	if err != nil {
		return 0, err
	}
	now := r.clk.Now().UTC()
	expiredCount := 0
	for _, n := range nodes {
		if n.Presence == PresenceOnline && !n.LeaseExpiresAt.IsZero() && !now.Before(n.LeaseExpiresAt) {
			next := PresenceOffline
			if isSandboxKind(n.Kind) && n.SandboxRef != nil && n.SandboxRef.Intent == IntentActive {
				next = PresenceSuspended
			}
			if err := r.SetPresence(ctx, n.Key, next); err == nil {
				expiredCount++
			}
		}
	}
	return expiredCount, nil
}

func (r *DefaultRegistry) reconcileNodePresence(ctx context.Context, node Node) Node {
	now := r.clk.Now().UTC()
	if node.Presence == PresenceOnline && !node.LeaseExpiresAt.IsZero() && !now.Before(node.LeaseExpiresAt) {
		next := PresenceOffline
		if isSandboxKind(node.Kind) && node.SandboxRef != nil && node.SandboxRef.Intent == IntentActive {
			next = PresenceSuspended
		}
		prev := node.Presence
		node.Presence = next
		_ = r.repo.Put(ctx, node)
		if r.presence != nil {
			_ = r.presence.Set(ctx, node.Key, next)
		}
		r.notifyState(ctx, node, prev)
	}
	return node
}

func (r *DefaultRegistry) consumeChallenge(key ids.NodeKey, nonce []byte) bool {
	if len(nonce) == 0 {
		return false
	}
	now := r.clk.Now().UTC()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneChallengesLocked(key, now)
	list := r.challenges[key]
	for i, c := range list {
		if bytes.Equal(c.nonce, nonce) {
			r.challenges[key] = append(list[:i], list[i+1:]...)
			return true
		}
	}
	return false
}

func (r *DefaultRegistry) pruneChallengesLocked(key ids.NodeKey, now time.Time) {
	list := r.challenges[key]
	if len(list) == 0 {
		return
	}
	kept := list[:0]
	for _, c := range list {
		if now.Before(c.expiresAt) {
			kept = append(kept, c)
		}
	}
	if len(kept) == 0 {
		delete(r.challenges, key)
	} else {
		r.challenges[key] = kept
	}
}

func (r *DefaultRegistry) lockNode(ctx context.Context, key ids.NodeKey) (lease.Unlock, error) {
	if r.locker == nil {
		return func(context.Context) error { return nil }, nil
	}
	return r.locker.Lock(ctx, "mesh:node:"+key.String(), 5*time.Second)
}

func (r *DefaultRegistry) notifyState(ctx context.Context, node Node, prev Presence) {
	if r.onStateChange != nil && prev != node.Presence {
		r.onStateChange(ctx, node, prev)
	}
}

func isValidKind(k Kind) bool {
	switch k {
	case KindDesktop, KindBYOServer, KindCloudSandbox, KindAgentSandbox:
		return true
	default:
		return false
	}
}

func isSandboxKind(k Kind) bool {
	return k == KindCloudSandbox || k == KindAgentSandbox
}

func matchesKinds(k Kind, allowed []Kind) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, a := range allowed {
		if a == k {
			return true
		}
	}
	return false
}
