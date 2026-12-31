package mesh

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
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

// PrincipalSharedNodeLister extends SharedNodeLister with full Principal
// awareness (groups, roles, tenant, label selectors, and L1 JWT embedded grants)
// without importing internal/control/grant (preserves R4 layering).
type PrincipalSharedNodeLister interface {
	SharedNodesForPrincipal(ctx context.Context, p auth.Principal, candidates []Node) ([]ids.NodeKey, error)
}

// StateHook is invoked on node online/offline transitions.
type StateHook func(ctx context.Context, node Node, prevPresence Presence)

// DeleteHook is invoked when a MeshNode is deleted (e.g. cascade WS kick + grant cleanup).
type DeleteHook func(ctx context.Context, node Node)

// BanHook is invoked when a MeshNode's banned flag changes (e.g. disconnect WS on ban).
type BanHook func(ctx context.Context, node Node)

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

// WithPrincipalSharedNodeLister attaches a group/label/JWT-aware shared node resolver.
func WithPrincipalSharedNodeLister(l PrincipalSharedNodeLister) ServiceOption {
	return func(r *DefaultRegistry) {
		r.principalSharedLister = l
	}
}

// WithStateHook registers a callback for presence transitions (e.g. webhook emission).
func WithStateHook(fn StateHook) ServiceOption {
	return func(r *DefaultRegistry) {
		r.onStateChange = fn
	}
}

// WithDeleteHook registers a callback invoked on Delete for cascading cleanup.
func WithDeleteHook(fn DeleteHook) ServiceOption {
	return func(r *DefaultRegistry) {
		r.onDelete = fn
	}
}

// WithBanHook registers a callback invoked on SetBanned for immediate disconnect.
func WithBanHook(fn BanHook) ServiceOption {
	return func(r *DefaultRegistry) {
		r.onBan = fn
	}
}

type pendingChallenge struct {
	nonce     []byte
	expiresAt time.Time
}

// DefaultRegistry implements Registry for all four MeshNode kinds
// (desktop | byo_server | cloud_sandbox | agent_sandbox).
type DefaultRegistry struct {
	repo                  Repository
	presence              PresenceStore
	locker                lease.Locker
	verifier              ProofVerifier
	clk                   clock.Clock
	challengeTTL          time.Duration
	heartbeatInterval     time.Duration
	presenceTTL           time.Duration
	sharedLister          SharedNodeLister
	principalSharedLister PrincipalSharedNodeLister
	onStateChange         StateHook
	onDelete              DeleteHook
	onBan                 BanHook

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

// SetDeleteHook sets or replaces the DeleteHook after construction.
func (r *DefaultRegistry) SetDeleteHook(fn DeleteHook) {
	r.mu.Lock()
	r.onDelete = fn
	r.mu.Unlock()
}

// SetBanHook sets or replaces the BanHook after construction.
func (r *DefaultRegistry) SetBanHook(fn BanHook) {
	r.mu.Lock()
	r.onBan = fn
	r.mu.Unlock()
}

// SetPrincipalSharedNodeLister sets or replaces the principal-aware shared node lister.
func (r *DefaultRegistry) SetPrincipalSharedNodeLister(l PrincipalSharedNodeLister) {
	r.mu.Lock()
	r.principalSharedLister = l
	r.mu.Unlock()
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

	// Reject banned nodes immediately at challenge time.
	if existing, err := r.repo.Get(ctx, key); err == nil && existing.Banned {
		return Challenge{}, ErrBanned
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

// Register verifies the signed challenge nonce, enforces cryptographic
// DeviceNetID == derive(PublicKey) binding, and registers or re-registers a MeshNode.
func (r *DefaultRegistry) Register(ctx context.Context, p auth.Principal, in RegisterInput) (Node, error) {
	if err := ids.ValidateNodeID(in.NodeID); err != nil {
		return Node{}, err
	}
	if in.ExternalID != "" {
		if err := ids.ValidateExternalID(in.ExternalID); err != nil {
			return Node{}, err
		}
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

	// Enforce cryptographic anchor: DeviceNetID MUST equal derive(PublicKey).
	derivedDNID, err := VerifyDeviceNetID(in.PublicKey, in.DeviceNetID)
	if err != nil {
		return Node{}, err
	}

	// Anti-hijacking: reject if another node already owns this DeviceNetID.
	if holder, dnErr := r.repo.GetByDeviceNetID(ctx, derivedDNID); dnErr == nil && holder.Key != key {
		return Node{}, fmt.Errorf("%w: device_net_id %s already bound to another node", ErrScopeViolation, derivedDNID)
	}

	now := r.clk.Now().UTC()
	var prevPresence Presence
	existing, err := r.repo.Get(ctx, key)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Node{}, err
	}
	if err == nil && existing.Banned {
		return Node{}, ErrBanned
	}

	// Enforce tenant-scoped ExternalID uniqueness across different nodes.
	if in.ExternalID != "" {
		if other, extErr := r.repo.GetByExternalID(ctx, key.Owner.TenantID, in.ExternalID); extErr == nil && other.Key != key {
			return Node{}, fmt.Errorf("%w: external_id %s already bound to node %s", ErrScopeViolation, in.ExternalID, other.Key.NodeID)
		}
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
		ExternalID:        in.ExternalID,
		DeviceNetID:       derivedDNID,
		PublicKey:         append([]byte(nil), in.PublicKey...),
		Kind:              kind,
		DisplayName:       in.DisplayName,
		Hostname:          in.Hostname,
		Capabilities:      normalizeCapabilities(in.Capabilities),
		Labels:            cloneLabels(in.Labels),
		Endpoints:         append([]string(nil), in.Endpoints...),
		AllowRemoteAccess: true,
		Banned:            false,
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
		node.Banned = existing.Banned
		if node.ExternalID == "" {
			node.ExternalID = existing.ExternalID
		}
		if node.DisplayName == "" {
			node.DisplayName = existing.DisplayName
		}
		if node.Hostname == "" {
			node.Hostname = existing.Hostname
		}
		if len(node.Capabilities) == 0 {
			node.Capabilities = normalizeCapabilities(existing.Capabilities)
		}
		if len(node.Labels) == 0 && len(existing.Labels) > 0 {
			node.Labels = cloneLabels(existing.Labels)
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
	if node.Banned {
		return ErrBanned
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
	if node.Banned {
		return ErrBanned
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
	if node.Banned {
		return 0, ErrBanned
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

// Get retrieves a MeshNode by its primary key, reconciling expired presence on read.
func (r *DefaultRegistry) Get(ctx context.Context, key ids.NodeKey) (Node, error) {
	node, err := r.repo.Get(ctx, key)
	if err != nil {
		return Node{}, err
	}
	return r.reconcileNodePresence(ctx, node), nil
}

// GetByExternalID resolves a MeshNode by customer business external_id within p's tenant.
func (r *DefaultRegistry) GetByExternalID(ctx context.Context, p auth.Principal, extID ids.ExternalID) (Node, error) {
	if err := ids.ValidateExternalID(extID); err != nil {
		return Node{}, err
	}
	node, err := r.repo.GetByExternalID(ctx, p.TenantID, extID)
	if err != nil {
		return Node{}, err
	}
	node = r.reconcileNodePresence(ctx, node)
	if node.Key.Owner == p.Owner() || p.HasRole(auth.RoleAdmin) || p.HasRole(auth.RoleService) {
		return node, nil
	}
	// Check if node is shared with p.
	sharedKeys := r.resolveSharedKeys(ctx, p, []Node{node})
	for _, sk := range sharedKeys {
		if sk == node.Key {
			return node, nil
		}
	}
	return Node{}, ErrScopeViolation
}

// GetByDeviceNetID resolves a MeshNode by its cryptographic DeviceNetID.
func (r *DefaultRegistry) GetByDeviceNetID(ctx context.Context, dnID ids.DeviceNetID) (Node, error) {
	if strings.TrimSpace(string(dnID)) == "" {
		return Node{}, ErrNotFound
	}
	node, err := r.repo.GetByDeviceNetID(ctx, dnID)
	if err != nil {
		return Node{}, err
	}
	return r.reconcileNodePresence(ctx, node), nil
}

// BatchGet resolves runtime status for multiple nodes by NodeIDs and/or ExternalIDs.
// Admin/service principals may query across all users within a tenant; regular users
// receive only their own and granted shared nodes.
func (r *DefaultRegistry) BatchGet(ctx context.Context, p auth.Principal, q BatchQuery) ([]Node, error) {
	tenant := q.TenantID
	if tenant == "" || (!p.HasRole(auth.RoleAdmin) && !p.HasRole(auth.RoleService)) {
		tenant = p.TenantID
	}
	isPrivileged := p.HasRole(auth.RoleAdmin) || p.HasRole(auth.RoleService)

	var ownerFilter *ids.Owner
	if !isPrivileged {
		// Query all tenant matches first so shared nodes can be filtered accurately.
		ownerFilter = nil
	}
	raw, err := r.repo.BatchGet(ctx, tenant, ownerFilter, q)
	if err != nil {
		return nil, err
	}
	if isPrivileged {
		out := make([]Node, 0, len(raw))
		for _, n := range raw {
			out = append(out, r.reconcileNodePresence(ctx, n))
		}
		return out, nil
	}

	// Regular user: filter to owned + shared nodes.
	var nonOwned []Node
	for _, n := range raw {
		if n.Key.Owner != p.Owner() {
			nonOwned = append(nonOwned, n)
		}
	}
	sharedSet := make(map[ids.NodeKey]struct{})
	for _, sk := range r.resolveSharedKeys(ctx, p, nonOwned) {
		sharedSet[sk] = struct{}{}
	}
	out := make([]Node, 0, len(raw))
	for _, n := range raw {
		if n.Key.Owner == p.Owner() {
			out = append(out, r.reconcileNodePresence(ctx, n))
			continue
		}
		if _, ok := sharedSet[n.Key]; ok {
			out = append(out, r.reconcileNodePresence(ctx, n))
		}
	}
	return out, nil
}

// List returns nodes owned by p (and optionally shared via user/group/label/JWT grants).
// Revoked sandbox nodes (IntentRevoked) are omitted by default unless f.IncludeRevoked is true.
func (r *DefaultRegistry) List(ctx context.Context, p auth.Principal, f ListFilter) ([]Node, error) {
	isPrivileged := p.HasRole(auth.RoleAdmin) || p.HasRole(auth.RoleService)
	var base []Node
	var err error
	if f.AllUsers && isPrivileged {
		base, err = r.repo.ListByTenant(ctx, p.TenantID)
	} else {
		base, err = r.repo.List(ctx, p.Owner(), f)
	}
	if err != nil {
		return nil, err
	}

	seen := make(map[ids.NodeKey]struct{}, len(base))
	out := make([]Node, 0, len(base))
	for _, n := range base {
		n = r.reconcileNodePresence(ctx, n)
		if !matchesListFilter(n, f) {
			continue
		}
		seen[n.Key] = struct{}{}
		out = append(out, n)
	}

	if f.IncludeShared && !(f.AllUsers && isPrivileged) {
		var candidates []Node
		if tenantNodes, terr := r.repo.ListByTenant(ctx, p.TenantID); terr == nil {
			for _, tn := range tenantNodes {
				if _, exists := seen[tn.Key]; !exists && tn.Key.Owner != p.Owner() {
					candidates = append(candidates, tn)
				}
			}
		}
		sharedKeys := r.resolveSharedKeys(ctx, p, candidates)
		for _, sk := range sharedKeys {
			if _, exists := seen[sk]; exists {
				continue
			}
			n, err := r.repo.Get(ctx, sk)
			if err != nil {
				continue
			}
			n = r.reconcileNodePresence(ctx, n)
			if !matchesListFilter(n, f) {
				continue
			}
			seen[sk] = struct{}{}
			out = append(out, n)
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

// Delete deletes a MeshNode (owner, admin, or service only) and fires the DeleteHook
// for cascading disconnect and grant revocation.
func (r *DefaultRegistry) Delete(ctx context.Context, p auth.Principal, key ids.NodeKey) error {
	if key.Owner != p.Owner() && !p.HasRole(auth.RoleAdmin) && !p.HasRole(auth.RoleService) {
		return ErrScopeViolation
	}
	unlock, err := r.lockNode(ctx, key)
	if err != nil {
		return err
	}
	defer func() { _ = unlock(ctx) }()

	node, err := r.repo.Get(ctx, key)
	if err != nil {
		return err
	}
	if err := r.repo.Delete(ctx, key); err != nil {
		return err
	}
	if r.presence != nil {
		_ = r.presence.Set(ctx, key, PresenceOffline)
	}
	r.mu.Lock()
	delete(r.challenges, key)
	delHook := r.onDelete
	r.mu.Unlock()
	if delHook != nil {
		delHook(ctx, node)
	}
	return nil
}

// SetBanned toggles administrative ban state on a MeshNode (admin or service only).
// Banning forces presence offline, clears pending challenges, and triggers BanHook.
func (r *DefaultRegistry) SetBanned(ctx context.Context, p auth.Principal, key ids.NodeKey, banned bool) (Node, error) {
	if !p.HasRole(auth.RoleAdmin) && !p.HasRole(auth.RoleService) {
		return Node{}, auth.ErrForbidden
	}
	unlock, err := r.lockNode(ctx, key)
	if err != nil {
		return Node{}, err
	}
	defer func() { _ = unlock(ctx) }()

	node, err := r.repo.Get(ctx, key)
	if err != nil {
		return Node{}, err
	}
	prev := node.Presence
	node.Banned = banned
	if banned {
		node.Presence = PresenceOffline
		node.LeaseExpiresAt = r.clk.Now().UTC()
	}
	node.ConfigVersion++
	if err := r.repo.Put(ctx, node); err != nil {
		return Node{}, err
	}
	if banned {
		if r.presence != nil {
			_ = r.presence.Set(ctx, key, PresenceOffline)
		}
		r.mu.Lock()
		delete(r.challenges, key)
		r.mu.Unlock()
		r.notifyState(ctx, node, prev)
	}
	r.mu.Lock()
	banHook := r.onBan
	r.mu.Unlock()
	if banHook != nil {
		banHook(ctx, node)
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
		if node.ExternalID == "" {
			node.ExternalID = existing.ExternalID
		}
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
		if len(node.Capabilities) == 0 {
			node.Capabilities = existing.Capabilities
		}
		if len(node.Labels) == 0 {
			node.Labels = cloneLabels(existing.Labels)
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
		node.Banned = existing.Banned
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

// FindBySandboxID locates the MeshNode explicitly linked to sandboxID via SandboxRef.
func (r *DefaultRegistry) FindBySandboxID(ctx context.Context, owner ids.Owner, sandboxID ids.SandboxID) (Node, bool, error) {
	nodes, err := r.repo.List(ctx, owner, ListFilter{IncludeRevoked: true})
	if err != nil {
		return Node{}, false, err
	}
	for _, n := range nodes {
		if n.SandboxRef != nil && n.SandboxRef.SandboxID == sandboxID {
			return r.reconcileNodePresence(ctx, n), true, nil
		}
	}
	return Node{}, false, nil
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

func (r *DefaultRegistry) resolveSharedKeys(ctx context.Context, p auth.Principal, candidates []Node) []ids.NodeKey {
	r.mu.Lock()
	pl := r.principalSharedLister
	sl := r.sharedLister
	r.mu.Unlock()

	if pl != nil {
		if keys, err := pl.SharedNodesForPrincipal(ctx, p, candidates); err == nil {
			return keys
		}
	}
	if sl != nil {
		if keys, err := sl.SharedNodesFor(ctx, p.Owner()); err == nil {
			return keys
		}
	}
	return nil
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

func matchesListFilter(n Node, f ListFilter) bool {
	if !f.IncludeRevoked && n.SandboxRef != nil && n.SandboxRef.Intent == IntentRevoked {
		return false
	}
	if !matchesKinds(n.Kind, f.Kinds) {
		return false
	}
	if f.ExternalID != "" && n.ExternalID != f.ExternalID {
		return false
	}
	for k, v := range f.Labels {
		if n.Labels == nil || n.Labels[k] != v {
			return false
		}
	}
	return true
}

func normalizeCapabilities(caps []string) []string {
	if len(caps) == 0 {
		return nil
	}
	out := make([]string, 0, len(caps))
	seen := make(map[string]struct{}, len(caps))
	for _, c := range caps {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if _, dup := seen[c]; dup {
			continue
		}
		seen[c] = struct{}{}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cloneLabels(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]string, len(src))
	for k, v := range src {
		k = strings.TrimSpace(k)
		if k != "" {
			dst[k] = strings.TrimSpace(v)
		}
	}
	if len(dst) == 0 {
		return nil
	}
	return dst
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
