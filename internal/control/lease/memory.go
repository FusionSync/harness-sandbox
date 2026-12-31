package lease

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

// ErrLockHeld is returned when a named lock is currently held by another caller.
var ErrLockHeld = errors.New("lease: lock already held")

// PreemptingStore is an optional extension to Store allowing coordinated
// preemption (e.g. during sandbox drift after revoking the old pod) while
// strictly bumping Epoch.
type PreemptingStore interface {
	Store
	Preempt(ctx context.Context, key, newHolder string, ttl time.Duration) (Lease, error)
}

// SnapshotState captures durable lease epochs and active leases for snapshot persistence.
type SnapshotState struct {
	LastEpoch map[string]Epoch `json:"lastEpoch"`
	Active    map[string]Lease `json:"active"`
}

type namedLock struct {
	token     uint64
	expiresAt time.Time
}

// MemoryStore is a thread-safe in-memory implementation of Store, PreemptingStore,
// and Locker with strictly monotonic fencing epochs.
type MemoryStore struct {
	clk clock.Clock

	mu        sync.Mutex
	lastEpoch map[string]Epoch
	active    map[string]Lease
	locks     map[string]namedLock
	nextTok   uint64
}

// NewMemoryStore creates a MemoryStore using clk (defaults to clock.Real()).
func NewMemoryStore(clk clock.Clock) *MemoryStore {
	if clk == nil {
		clk = clock.Real()
	}
	return &MemoryStore{
		clk:       clk,
		lastEpoch: make(map[string]Epoch),
		active:    make(map[string]Lease),
		locks:     make(map[string]namedLock),
	}
}

// Acquire obtains or renews a single-writer lease for key.
// If key has no active lease (or its previous lease expired), Epoch is strictly
// incremented so no previous holder can ever reuse an epoch.
func (s *MemoryStore) Acquire(ctx context.Context, key, holder string, ttl time.Duration) (Lease, error) {
	if err := ctx.Err(); err != nil {
		return Lease{}, err
	}
	if key == "" || holder == "" {
		return Lease{}, fmt.Errorf("lease: key and holder are required")
	}
	if ttl <= 0 {
		ttl = 30 * time.Second
	}

	now := s.clk.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	if cur, ok := s.active[key]; ok {
		if now.Before(cur.ExpiresAt) {
			if cur.Holder == holder {
				cur.ExpiresAt = now.Add(ttl)
				s.active[key] = cur
				return cur, nil
			}
			return Lease{}, ErrHeld
		}
		// Expired lease: delete and fall through to bump epoch.
		delete(s.active, key)
	}

	nextEpoch := s.lastEpoch[key] + 1
	s.lastEpoch[key] = nextEpoch
	l := Lease{
		Key:       key,
		Holder:    holder,
		Epoch:     nextEpoch,
		ExpiresAt: now.Add(ttl),
	}
	s.active[key] = l
	return l, nil
}

// Preempt forcibly transfers ownership of key to newHolder with a strictly higher Epoch.
func (s *MemoryStore) Preempt(ctx context.Context, key, newHolder string, ttl time.Duration) (Lease, error) {
	if err := ctx.Err(); err != nil {
		return Lease{}, err
	}
	if key == "" || newHolder == "" {
		return Lease{}, fmt.Errorf("lease: key and holder are required")
	}
	if ttl <= 0 {
		ttl = 30 * time.Second
	}

	now := s.clk.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	nextEpoch := s.lastEpoch[key] + 1
	s.lastEpoch[key] = nextEpoch
	l := Lease{
		Key:       key,
		Holder:    newHolder,
		Epoch:     nextEpoch,
		ExpiresAt: now.Add(ttl),
	}
	s.active[key] = l
	return l, nil
}

// Renew performs a CAS renewal requiring matching holder, epoch, and unexpired lease.
func (s *MemoryStore) Renew(ctx context.Context, l Lease, ttl time.Duration) (Lease, error) {
	if err := ctx.Err(); err != nil {
		return Lease{}, err
	}
	if ttl <= 0 {
		ttl = 30 * time.Second
	}

	now := s.clk.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	if last := s.lastEpoch[l.Key]; l.Epoch < last {
		return Lease{}, ErrStaleEpoch
	}
	cur, ok := s.active[l.Key]
	if !ok || !now.Before(cur.ExpiresAt) {
		delete(s.active, l.Key)
		return Lease{}, ErrNotHolder
	}
	if cur.Epoch != l.Epoch {
		return Lease{}, ErrStaleEpoch
	}
	if cur.Holder != l.Holder {
		return Lease{}, ErrNotHolder
	}
	cur.ExpiresAt = now.Add(ttl)
	s.active[l.Key] = cur
	return cur, nil
}

// Release releases l via CAS (holder + epoch must match) while preserving lastEpoch.
func (s *MemoryStore) Release(ctx context.Context, l Lease) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if last := s.lastEpoch[l.Key]; l.Epoch < last {
		return ErrStaleEpoch
	}
	cur, ok := s.active[l.Key]
	if !ok {
		return nil
	}
	if cur.Epoch != l.Epoch {
		return ErrStaleEpoch
	}
	if cur.Holder != l.Holder {
		return ErrNotHolder
	}
	delete(s.active, l.Key)
	return nil
}

// Get returns the active unexpired lease for key.
func (s *MemoryStore) Get(ctx context.Context, key string) (Lease, bool, error) {
	if err := ctx.Err(); err != nil {
		return Lease{}, false, err
	}
	now := s.clk.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	cur, ok := s.active[key]
	if !ok || !now.Before(cur.ExpiresAt) {
		delete(s.active, key)
		return Lease{}, false, nil
	}
	return cur, true, nil
}

// ValidateEpoch verifies that epoch is not stale relative to the highest known epoch for key.
func (s *MemoryStore) ValidateEpoch(key string, epoch Epoch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if last := s.lastEpoch[key]; epoch < last {
		return ErrStaleEpoch
	}
	return nil
}

// Lock acquires a short-lived named mutex with TTL.
func (s *MemoryStore) Lock(ctx context.Context, name string, ttl time.Duration) (Unlock, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if ttl <= 0 {
		ttl = 5 * time.Second
	}
	now := s.clk.Now().UTC()
	s.mu.Lock()
	if cur, ok := s.locks[name]; ok && now.Before(cur.expiresAt) {
		s.mu.Unlock()
		return nil, ErrLockHeld
	}
	s.nextTok++
	tok := s.nextTok
	s.locks[name] = namedLock{token: tok, expiresAt: now.Add(ttl)}
	s.mu.Unlock()

	var once sync.Once
	return func(context.Context) error {
		once.Do(func() {
			s.mu.Lock()
			if cur, ok := s.locks[name]; ok && cur.token == tok {
				delete(s.locks, name)
			}
			s.mu.Unlock()
		})
		return nil
	}, nil
}

// ExportSnapshot returns a deep copy of lease state for persistence.
func (s *MemoryStore) ExportSnapshot() SnapshotState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := SnapshotState{
		LastEpoch: make(map[string]Epoch, len(s.lastEpoch)),
		Active:    make(map[string]Lease, len(s.active)),
	}
	for k, v := range s.lastEpoch {
		out.LastEpoch[k] = v
	}
	for k, v := range s.active {
		out.Active[k] = v
	}
	return out
}

// ImportSnapshot restores lease state from a snapshot.
func (s *MemoryStore) ImportSnapshot(st SnapshotState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st.LastEpoch != nil {
		s.lastEpoch = make(map[string]Epoch, len(st.LastEpoch))
		for k, v := range st.LastEpoch {
			s.lastEpoch[k] = v
		}
	}
	if st.Active != nil {
		s.active = make(map[string]Lease, len(st.Active))
		for k, v := range st.Active {
			s.active[k] = v
		}
	}
}
