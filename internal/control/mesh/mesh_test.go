package mesh

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/lease"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

type memRepo struct {
	mu    sync.RWMutex
	nodes map[ids.NodeKey]Node
}

func newMemRepo() *memRepo { return &memRepo{nodes: make(map[ids.NodeKey]Node)} }

func (m *memRepo) Get(_ context.Context, key ids.NodeKey) (Node, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n, ok := m.nodes[key]
	if !ok {
		return Node{}, ErrNotFound
	}
	return n, nil
}
func (m *memRepo) Put(_ context.Context, n Node) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nodes[n.Key] = n
	return nil
}
func (m *memRepo) List(_ context.Context, owner ids.Owner, _ ListFilter) ([]Node, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Node
	for k, n := range m.nodes {
		if k.Owner == owner {
			out = append(out, n)
		}
	}
	return out, nil
}
func (m *memRepo) Delete(_ context.Context, key ids.NodeKey) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.nodes, key)
	return nil
}

func TestMeshChallengeRegisterHeartbeat409AndSandboxSuspend(t *testing.T) {
	fakeClk := clock.NewFake(time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC))
	repo := newMemRepo()
	locker := lease.NewMemoryStore(fakeClk)
	reg := NewRegistry(repo, nil, locker, WithClock(fakeClk), WithHeartbeatInterval(60*time.Second, 180*time.Second))

	ctx := context.Background()
	p := auth.Principal{TenantID: "t1", UserID: "u1", Roles: []string{auth.RoleUser}}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Challenge + Register desktop node.
	ch, err := reg.Challenge(ctx, p, "desk-1")
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, ch.Nonce)
	node, err := reg.Register(ctx, p, RegisterInput{
		NodeID:      "desk-1",
		DeviceNetID: "dn-desk-1",
		PublicKey:   pub,
		Nonce:       ch.Nonce,
		Signature:   sig,
		BootID:      "boot-1",
		Kind:        KindDesktop,
		DisplayName: "My Laptop",
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if node.Presence != PresenceOnline || node.BootID != "boot-1" {
		t.Fatalf("unexpected node: %+v", node)
	}

	// 2. Heartbeat with matching boot_id succeeds; stale boot_id yields ErrStaleBoot (409).
	next, err := reg.Heartbeat(ctx, p, "desk-1", "boot-1")
	if err != nil || next != 60*time.Second {
		t.Fatalf("Heartbeat: next=%v err=%v", next, err)
	}
	if _, err := reg.Heartbeat(ctx, p, "desk-1", "boot-old"); !errors.Is(err, ErrStaleBoot) {
		t.Fatalf("expected ErrStaleBoot, got %v", err)
	}

	// 3. Ready emits ReadyEvent.
	if err := reg.Ready(ctx, p, "desk-1", "boot-1"); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-reg.ReadyEvents():
		if ev.Key.NodeID != "desk-1" || ev.BootID != "boot-1" {
			t.Fatalf("unexpected ReadyEvent: %+v", ev)
		}
	default:
		t.Fatal("expected ReadyEvent on channel")
	}

	// 4. Register a cloud_sandbox node with Active intent; after TTL expiry it becomes suspended (NOT deleted).
	sbKey := ids.NodeKey{Owner: p.Owner(), NodeID: "sb-1"}
	if err := reg.UpsertSandboxNode(ctx, Node{
		Key:      sbKey,
		Kind:     KindCloudSandbox,
		Presence: PresenceOnline,
		BootID:   "sb-boot-1",
		SandboxRef: &SandboxRef{
			SandboxID: "sb-1",
			Pool:      "shared",
			Intent:    IntentActive,
		},
		LeaseExpiresAt: fakeClk.Now().Add(180 * time.Second),
	}); err != nil {
		t.Fatal(err)
	}

	fakeClk.Advance(200 * time.Second)
	list, err := reg.List(ctx, p, ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 nodes in list (including suspended cloud_sandbox), got %d", len(list))
	}
	byID := make(map[ids.NodeID]Node)
	for _, n := range list {
		byID[n.Key.NodeID] = n
	}
	if byID["desk-1"].Presence != PresenceOffline {
		t.Fatalf("expected desktop to expire to offline, got %s", byID["desk-1"].Presence)
	}
	if byID["sb-1"].Presence != PresenceSuspended {
		t.Fatalf("expected active cloud_sandbox to expire to suspended, got %s", byID["sb-1"].Presence)
	}
}
