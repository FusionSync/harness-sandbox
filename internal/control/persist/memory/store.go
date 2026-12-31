// Package memory implements all harness-control persistence ports
// (mesh.Repository, mesh.PresenceStore, grant.Repository,
// scheduler.IntentRepository, wake.PendingStore, lease.Store, lease.Locker)
// using a concurrency-safe in-memory store with optional atomic local JSON
// snapshot persistence.
//
// For multi-replica production deployments, future adapters persist/postgres
// and persist/redis implement the exact same domain ports.
package memory

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/grant"
	"github.com/harness-sandbox/harness-sandbox/internal/control/lease"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/scheduler"
	"github.com/harness-sandbox/harness-sandbox/internal/control/wake"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

// Compile-time port compliance checks matching production postgres/redis contracts.
var (
	_ mesh.Repository            = (*Store)(nil)
	_ mesh.PresenceStore         = (*presenceAdapter)(nil)
	_ grant.BindingRepository    = (*grantAdapter)(nil)
	_ scheduler.IntentRepository = (*Store)(nil)
	_ wake.PendingStore          = (*Store)(nil)
	_ lease.PreemptingStore      = (*leaseAdapter)(nil)
	_ lease.Locker               = (*Store)(nil)
)

// Option configures Store.
type Option func(*Store)

// WithClock injects a clock.Clock.
func WithClock(clk clock.Clock) Option {
	return func(s *Store) {
		if clk != nil {
			s.clk = clk
		}
	}
}

// WithSnapshotFile enables atomic local JSON snapshot persistence at path.
func WithSnapshotFile(path string) Option {
	return func(s *Store) {
		s.snapshotPath = path
	}
}

type presenceEntry struct {
	Presence  mesh.Presence `json:"presence"`
	BootID    ids.BootID    `json:"bootId"`
	ExpiresAt time.Time     `json:"expiresAt"`
}

// Store is the unified thread-safe in-memory persistence adapter for harness-control.
type Store struct {
	clk          clock.Clock
	snapshotPath string

	mu          sync.RWMutex
	nodes       map[ids.NodeKey]mesh.Node
	presences   map[ids.NodeKey]presenceEntry
	grants      map[string]grant.Grant
	intents     map[ids.SandboxID]scheduler.Intent
	placements  map[ids.SandboxID]scheduler.Placement
	pendingWake map[ids.NodeKey][]wake.Pending
	leases      *lease.MemoryStore
}

// NewStore creates a Store. If WithSnapshotFile was set and the file exists, it loads state atomically.
func NewStore(opts ...Option) (*Store, error) {
	s := &Store{
		clk:         clock.Real(),
		nodes:       make(map[ids.NodeKey]mesh.Node),
		presences:   make(map[ids.NodeKey]presenceEntry),
		grants:      make(map[string]grant.Grant),
		intents:     make(map[ids.SandboxID]scheduler.Intent),
		placements:  make(map[ids.SandboxID]scheduler.Placement),
		pendingWake: make(map[ids.NodeKey][]wake.Pending),
	}
	for _, opt := range opts {
		opt(s)
	}
	s.leases = lease.NewMemoryStore(s.clk)

	if s.snapshotPath != "" {
		if err := s.LoadSnapshot(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// --- mesh.Repository ---

func (s *Store) Get(ctx context.Context, key ids.NodeKey) (mesh.Node, error) {
	if err := ctx.Err(); err != nil {
		return mesh.Node{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	n, ok := s.nodes[key]
	if !ok {
		return mesh.Node{}, mesh.ErrNotFound
	}
	return cloneNode(n), nil
}

func (s *Store) Put(ctx context.Context, n mesh.Node) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	s.nodes[n.Key] = cloneNode(n)
	s.mu.Unlock()
	return s.persistIfEnabled()
}

func (s *Store) List(ctx context.Context, owner ids.Owner, _ mesh.ListFilter) ([]mesh.Node, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	out := make([]mesh.Node, 0)
	for k, n := range s.nodes {
		if k.Owner == owner {
			out = append(out, cloneNode(n))
		}
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Key.NodeID < out[j].Key.NodeID })
	return out, nil
}

func (s *Store) Delete(ctx context.Context, key ids.NodeKey) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.nodes, key)
	delete(s.presences, key)
	s.mu.Unlock()
	return s.persistIfEnabled()
}

func (s *Store) GetByExternalID(ctx context.Context, tenant ids.TenantID, extID ids.ExternalID) (mesh.Node, error) {
	if err := ctx.Err(); err != nil {
		return mesh.Node{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for k, n := range s.nodes {
		if k.Owner.TenantID == tenant && n.ExternalID == extID {
			return cloneNode(n), nil
		}
	}
	return mesh.Node{}, mesh.ErrNotFound
}

func (s *Store) GetByDeviceNetID(ctx context.Context, dnID ids.DeviceNetID) (mesh.Node, error) {
	if err := ctx.Err(); err != nil {
		return mesh.Node{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, n := range s.nodes {
		if n.DeviceNetID == dnID {
			return cloneNode(n), nil
		}
	}
	return mesh.Node{}, mesh.ErrNotFound
}

func (s *Store) ListByTenant(ctx context.Context, tenant ids.TenantID) ([]mesh.Node, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	out := make([]mesh.Node, 0)
	for k, n := range s.nodes {
		if k.Owner.TenantID == tenant {
			out = append(out, cloneNode(n))
		}
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Key.String() < out[j].Key.String() })
	return out, nil
}

func (s *Store) BatchGet(ctx context.Context, tenant ids.TenantID, owner *ids.Owner, q mesh.BatchQuery) ([]mesh.Node, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	nodeIDSet := make(map[ids.NodeID]struct{}, len(q.NodeIDs))
	for _, id := range q.NodeIDs {
		nodeIDSet[id] = struct{}{}
	}
	extIDSet := make(map[ids.ExternalID]struct{}, len(q.ExternalIDs))
	for _, id := range q.ExternalIDs {
		extIDSet[id] = struct{}{}
	}
	s.mu.RLock()
	out := make([]mesh.Node, 0)
	for k, n := range s.nodes {
		if tenant != "" && k.Owner.TenantID != tenant {
			continue
		}
		if owner != nil && k.Owner != *owner {
			continue
		}
		_, byNode := nodeIDSet[k.NodeID]
		_, byExt := extIDSet[n.ExternalID]
		if byNode || (n.ExternalID != "" && byExt) {
			out = append(out, cloneNode(n))
		}
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Key.String() < out[j].Key.String() })
	return out, nil
}

// --- mesh.PresenceStore ---

func (s *Store) Touch(ctx context.Context, key ids.NodeKey, boot ids.BootID, ttl time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	now := s.clk.Now().UTC()
	s.mu.Lock()
	cur := s.presences[key]
	cur.BootID = boot
	if cur.Presence == "" {
		cur.Presence = mesh.PresenceOnline
	}
	cur.ExpiresAt = now.Add(ttl)
	s.presences[key] = cur
	s.mu.Unlock()
	return nil
}

func (s *Store) Set(ctx context.Context, key ids.NodeKey, p mesh.Presence) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	cur := s.presences[key]
	cur.Presence = p
	s.presences[key] = cur
	s.mu.Unlock()
	return nil
}

func (s *Store) GetPresence(ctx context.Context, key ids.NodeKey) (mesh.Presence, ids.BootID, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	cur, ok := s.presences[key]
	if !ok {
		return mesh.PresenceOffline, "", nil
	}
	return cur.Presence, cur.BootID, nil
}

// PresenceStoreAdapter returns a mesh.PresenceStore view (needed because mesh.Repository.Get
// and mesh.PresenceStore.Get share the method name Get with different signatures).
func (s *Store) PresenceStoreAdapter() mesh.PresenceStore {
	return &presenceAdapter{s: s}
}

type presenceAdapter struct{ s *Store }

func (a *presenceAdapter) Touch(ctx context.Context, key ids.NodeKey, boot ids.BootID, ttl time.Duration) error {
	return a.s.Touch(ctx, key, boot, ttl)
}
func (a *presenceAdapter) Set(ctx context.Context, key ids.NodeKey, p mesh.Presence) error {
	return a.s.Set(ctx, key, p)
}
func (a *presenceAdapter) Get(ctx context.Context, key ids.NodeKey) (mesh.Presence, ids.BootID, error) {
	return a.s.GetPresence(ctx, key)
}

// --- grant.Repository ---

func (s *Store) GrantRepositoryAdapter() grant.Repository {
	return &grantAdapter{s: s}
}

type grantAdapter struct{ s *Store }

func (a *grantAdapter) Put(ctx context.Context, g grant.Grant) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.s.mu.Lock()
	a.s.grants[g.ID] = cloneGrant(g)
	a.s.mu.Unlock()
	return a.s.persistIfEnabled()
}

func (a *grantAdapter) Delete(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.s.mu.Lock()
	delete(a.s.grants, id)
	a.s.mu.Unlock()
	return a.s.persistIfEnabled()
}

func (a *grantAdapter) ListByResource(ctx context.Context, res ids.NodeKey) ([]grant.Grant, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.s.mu.RLock()
	defer a.s.mu.RUnlock()
	var out []grant.Grant
	for _, g := range a.s.grants {
		if g.Resource == res {
			out = append(out, cloneGrant(g))
		}
	}
	return out, nil
}

func (a *grantAdapter) ListByGrantee(ctx context.Context, grantee ids.Owner) ([]grant.Grant, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.s.mu.RLock()
	defer a.s.mu.RUnlock()
	var out []grant.Grant
	for _, g := range a.s.grants {
		if g.Grantee == grantee {
			out = append(out, cloneGrant(g))
		}
	}
	return out, nil
}

func (a *grantAdapter) ListByOwner(ctx context.Context, owner ids.Owner) ([]grant.Grant, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.s.mu.RLock()
	defer a.s.mu.RUnlock()
	var out []grant.Grant
	for _, g := range a.s.grants {
		if g.Resource.Owner == owner {
			out = append(out, cloneGrant(g))
		}
	}
	return out, nil
}

func (a *grantAdapter) ListAll(ctx context.Context) ([]grant.Grant, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.s.mu.RLock()
	out := make([]grant.Grant, 0, len(a.s.grants))
	for _, g := range a.s.grants {
		out = append(out, cloneGrant(g))
	}
	a.s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (a *grantAdapter) GetByExternalRef(ctx context.Context, tenant ids.TenantID, externalRef string) (grant.Grant, error) {
	if err := ctx.Err(); err != nil {
		return grant.Grant{}, err
	}
	a.s.mu.RLock()
	defer a.s.mu.RUnlock()
	for _, g := range a.s.grants {
		if g.ExternalRef != externalRef || externalRef == "" {
			continue
		}
		if grantMatchesTenant(g, tenant) {
			return cloneGrant(g), nil
		}
	}
	return grant.Grant{}, grant.ErrNotFound
}

func (a *grantAdapter) DeleteByExternalRef(ctx context.Context, tenant ids.TenantID, externalRef string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.s.mu.Lock()
	for id, g := range a.s.grants {
		if g.ExternalRef == externalRef && externalRef != "" && grantMatchesTenant(g, tenant) {
			delete(a.s.grants, id)
		}
	}
	a.s.mu.Unlock()
	return a.s.persistIfEnabled()
}

func (a *grantAdapter) DeleteByResource(ctx context.Context, res ids.NodeKey) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	a.s.mu.Lock()
	removed := 0
	for id, g := range a.s.grants {
		if g.Resource == res || (g.Selector != nil && g.Selector.NodeKey == res) {
			delete(a.s.grants, id)
			removed++
		}
	}
	a.s.mu.Unlock()
	if err := a.s.persistIfEnabled(); err != nil {
		return removed, err
	}
	return removed, nil
}

func grantMatchesTenant(g grant.Grant, tenant ids.TenantID) bool {
	if tenant == "" {
		return true
	}
	return g.CreatedBy.TenantID == tenant ||
		g.Resource.Owner.TenantID == tenant ||
		g.Grantee.TenantID == tenant ||
		(g.Subject != nil && g.Subject.TenantID == tenant)
}

func cloneGrant(g grant.Grant) grant.Grant {
	g.Capabilities = append([]string(nil), g.Capabilities...)
	g.Protocols = append([]string(nil), g.Protocols...)
	g.Scopes = append([]string(nil), g.Scopes...)
	if g.Subject != nil {
		cp := *g.Subject
		g.Subject = &cp
	}
	if g.Selector != nil {
		cp := *g.Selector
		if len(g.Selector.Labels) > 0 {
			cp.Labels = make(map[string]string, len(g.Selector.Labels))
			for k, v := range g.Selector.Labels {
				cp.Labels[k] = v
			}
		}
		g.Selector = &cp
	}
	return g
}

// --- scheduler.IntentRepository ---

func (s *Store) PutIntent(ctx context.Context, in scheduler.Intent) (scheduler.Intent, error) {
	if err := ctx.Err(); err != nil {
		return scheduler.Intent{}, err
	}
	s.mu.Lock()
	if prev, ok := s.intents[in.SandboxID]; ok {
		in.Generation = prev.Generation + 1
	} else if in.Generation <= 0 {
		in.Generation = 1
	}
	s.intents[in.SandboxID] = in
	s.mu.Unlock()
	if err := s.persistIfEnabled(); err != nil {
		return scheduler.Intent{}, err
	}
	return in, nil
}

func (s *Store) GetIntent(ctx context.Context, id ids.SandboxID) (scheduler.Intent, error) {
	if err := ctx.Err(); err != nil {
		return scheduler.Intent{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	in, ok := s.intents[id]
	if !ok {
		return scheduler.Intent{}, scheduler.ErrNotFound
	}
	return in, nil
}

func (s *Store) ListIntents(ctx context.Context, owner *ids.Owner, cursor string, limit int) ([]scheduler.Intent, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	s.mu.RLock()
	all := make([]scheduler.Intent, 0, len(s.intents))
	for _, in := range s.intents {
		if owner != nil && in.Owner != *owner {
			continue
		}
		if cursor != "" && string(in.SandboxID) <= cursor {
			continue
		}
		all = append(all, in)
	}
	s.mu.RUnlock()

	sort.Slice(all, func(i, j int) bool { return all[i].SandboxID < all[j].SandboxID })
	if limit > 0 && len(all) > limit {
		nextCursor := string(all[limit-1].SandboxID)
		return all[:limit], nextCursor, nil
	}
	return all, "", nil
}

func (s *Store) PutPlacement(ctx context.Context, p scheduler.Placement) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	s.placements[p.SandboxID] = p
	s.mu.Unlock()
	return s.persistIfEnabled()
}

func (s *Store) GetPlacement(ctx context.Context, id ids.SandboxID) (scheduler.Placement, bool, error) {
	if err := ctx.Err(); err != nil {
		return scheduler.Placement{}, false, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.placements[id]
	return p, ok, nil
}

func (s *Store) DeletePlacement(ctx context.Context, id ids.SandboxID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.placements, id)
	s.mu.Unlock()
	return s.persistIfEnabled()
}

// --- wake.PendingStore ---

func (s *Store) Hold(ctx context.Context, target ids.NodeKey, p wake.Pending) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	s.pendingWake[target] = append(s.pendingWake[target], p)
	s.mu.Unlock()
	return nil
}

func (s *Store) Take(ctx context.Context, target ids.NodeKey) ([]wake.Pending, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	out := s.pendingWake[target]
	delete(s.pendingWake, target)
	s.mu.Unlock()
	return out, nil
}

func (s *Store) Expired(ctx context.Context, now time.Time) ([]wake.Pending, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var expired []wake.Pending
	for k, list := range s.pendingWake {
		var kept []wake.Pending
		for _, p := range list {
			if !now.Before(p.ExpiresAt) {
				expired = append(expired, p)
			} else {
				kept = append(kept, p)
			}
		}
		if len(kept) == 0 {
			delete(s.pendingWake, k)
		} else {
			s.pendingWake[k] = kept
		}
	}
	return expired, nil
}

// --- lease.Store & lease.PreemptingStore & lease.Locker ---

func (s *Store) LeaseStoreAdapter() lease.PreemptingStore {
	return &leaseAdapter{s: s}
}

type leaseAdapter struct{ s *Store }

func (a *leaseAdapter) Acquire(ctx context.Context, key, holder string, ttl time.Duration) (lease.Lease, error) {
	l, err := a.s.leases.Acquire(ctx, key, holder, ttl)
	if err == nil {
		_ = a.s.persistIfEnabled()
	}
	return l, err
}
func (a *leaseAdapter) Preempt(ctx context.Context, key, holder string, ttl time.Duration) (lease.Lease, error) {
	l, err := a.s.leases.Preempt(ctx, key, holder, ttl)
	if err == nil {
		_ = a.s.persistIfEnabled()
	}
	return l, err
}
func (a *leaseAdapter) Renew(ctx context.Context, l lease.Lease, ttl time.Duration) (lease.Lease, error) {
	return a.s.leases.Renew(ctx, l, ttl)
}
func (a *leaseAdapter) Release(ctx context.Context, l lease.Lease) error {
	err := a.s.leases.Release(ctx, l)
	if err == nil {
		_ = a.s.persistIfEnabled()
	}
	return err
}
func (a *leaseAdapter) Get(ctx context.Context, key string) (lease.Lease, bool, error) {
	return a.s.leases.Get(ctx, key)
}

func (s *Store) Lock(ctx context.Context, name string, ttl time.Duration) (lease.Unlock, error) {
	return s.leases.Lock(ctx, name, ttl)
}

func cloneNode(n mesh.Node) mesh.Node {
	n.PublicKey = append([]byte(nil), n.PublicKey...)
	n.Capabilities = append([]string(nil), n.Capabilities...)
	n.Endpoints = append([]string(nil), n.Endpoints...)
	if len(n.Labels) > 0 {
		cp := make(map[string]string, len(n.Labels))
		for k, v := range n.Labels {
			cp[k] = v
		}
		n.Labels = cp
	}
	if n.SandboxRef != nil {
		cp := *n.SandboxRef
		n.SandboxRef = &cp
	}
	return n
}
