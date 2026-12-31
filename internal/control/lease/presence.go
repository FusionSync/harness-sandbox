package lease

import (
	"context"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

// PresenceStore abstracts live node presence + boot_id + endpoints storage
// (implemented by both MemoryPresence and RedisManager).
type PresenceStore interface {
	SetPresence(ctx context.Context, nodeID string, st PresenceState, ttl time.Duration) error
	GetPresence(ctx context.Context, nodeID string) (PresenceState, bool, error)
}

// PairingStore abstracts short-lived one-time pairing code storage.
type PairingStore interface {
	SetPairingCode(ctx context.Context, code string, value []byte, ttl time.Duration) error
	TakePairingCode(ctx context.Context, code string) ([]byte, bool, error)
}

type memPresenceEntry struct {
	state     PresenceState
	expiresAt time.Time
}

type memPairEntry struct {
	value     []byte
	expiresAt time.Time
}

// MemoryPresence provides an in-memory PresenceStore and PairingStore for
// single-node standalone dev and unit tests.
type MemoryPresence struct {
	clk   clock.Clock
	mu    sync.Mutex
	items map[string]memPresenceEntry
	pairs map[string]memPairEntry
}

// NewMemoryPresence creates a MemoryPresence store.
func NewMemoryPresence(clk clock.Clock) *MemoryPresence {
	if clk == nil {
		clk = clock.Real()
	}
	return &MemoryPresence{
		clk:   clk,
		items: make(map[string]memPresenceEntry),
		pairs: make(map[string]memPairEntry),
	}
}

func (m *MemoryPresence) SetPresence(_ context.Context, nodeID string, st PresenceState, ttl time.Duration) error {
	now := m.clk.Now().UTC()
	if st.LastSeenAt.IsZero() {
		st.LastSeenAt = now
	}
	var exp time.Time
	if ttl > 0 {
		exp = now.Add(ttl)
	}
	m.mu.Lock()
	m.items[nodeID] = memPresenceEntry{state: st, expiresAt: exp}
	m.mu.Unlock()
	return nil
}

func (m *MemoryPresence) GetPresence(_ context.Context, nodeID string) (PresenceState, bool, error) {
	now := m.clk.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.items[nodeID]
	if !ok {
		return PresenceState{Presence: "offline"}, false, nil
	}
	if !entry.expiresAt.IsZero() && !now.Before(entry.expiresAt) {
		delete(m.items, nodeID)
		return PresenceState{Presence: "offline"}, false, nil
	}
	return entry.state, true, nil
}

func (m *MemoryPresence) SetPairingCode(_ context.Context, code string, value []byte, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	m.mu.Lock()
	m.pairs[code] = memPairEntry{
		value:     append([]byte(nil), value...),
		expiresAt: m.clk.Now().UTC().Add(ttl),
	}
	m.mu.Unlock()
	return nil
}

func (m *MemoryPresence) TakePairingCode(_ context.Context, code string) ([]byte, bool, error) {
	now := m.clk.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.pairs[code]
	if !ok {
		return nil, false, nil
	}
	delete(m.pairs, code)
	if !now.Before(entry.expiresAt) {
		return nil, false, nil
	}
	return entry.value, true, nil
}
