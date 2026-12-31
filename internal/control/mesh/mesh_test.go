package mesh

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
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
func (m *memRepo) GetByExternalID(_ context.Context, tenant ids.TenantID, extID ids.ExternalID) (Node, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for k, n := range m.nodes {
		if k.Owner.TenantID == tenant && n.ExternalID == extID {
			return n, nil
		}
	}
	return Node{}, ErrNotFound
}
func (m *memRepo) GetByDeviceNetID(_ context.Context, dnID ids.DeviceNetID) (Node, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, n := range m.nodes {
		if n.DeviceNetID == dnID {
			return n, nil
		}
	}
	return Node{}, ErrNotFound
}
func (m *memRepo) ListByTenant(_ context.Context, tenant ids.TenantID) ([]Node, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Node
	for k, n := range m.nodes {
		if k.Owner.TenantID == tenant {
			out = append(out, n)
		}
	}
	return out, nil
}
func (m *memRepo) BatchGet(_ context.Context, tenant ids.TenantID, owner *ids.Owner, q BatchQuery) ([]Node, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	nSet := make(map[ids.NodeID]struct{}, len(q.NodeIDs))
	for _, id := range q.NodeIDs {
		nSet[id] = struct{}{}
	}
	eSet := make(map[ids.ExternalID]struct{}, len(q.ExternalIDs))
	for _, id := range q.ExternalIDs {
		eSet[id] = struct{}{}
	}
	var out []Node
	for k, n := range m.nodes {
		if tenant != "" && k.Owner.TenantID != tenant {
			continue
		}
		if owner != nil && k.Owner != *owner {
			continue
		}
		_, okN := nSet[k.NodeID]
		_, okE := eSet[n.ExternalID]
		if okN || (n.ExternalID != "" && okE) {
			out = append(out, n)
		}
	}
	return out, nil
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
	dnID, err := DeriveDeviceNetID(pub)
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
		DeviceNetID: dnID,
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
	if node.Presence != PresenceOnline || node.BootID != "boot-1" || node.DeviceNetID != dnID {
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

func TestStage5DualAnchorBindingBanDeleteBatchAndRevokedFilter(t *testing.T) {
	fakeClk := clock.NewFake(time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC))
	repo := newMemRepo()
	locker := lease.NewMemoryStore(fakeClk)
	reg := NewRegistry(repo, nil, locker, WithClock(fakeClk))
	ctx := context.Background()

	alice := auth.Principal{TenantID: "acme", UserID: "alice", Roles: []string{auth.RoleUser}}
	bob := auth.Principal{TenantID: "acme", UserID: "bob", Roles: []string{auth.RoleUser}, Groups: []string{"team-eng"}}
	admin := auth.Principal{TenantID: "acme", UserID: "ops", Roles: []string{auth.RoleAdmin}}

	pubA, privA, _ := ed25519.GenerateKey(rand.Reader)
	spkiDER, _ := x509.MarshalPKIXPublicKey(pubA)
	spkiPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: spkiDER})

	// 1. Verify raw Ed25519 and PKIX PEM derive the EXACT same DeviceNetID as TS device-identity.ts.
	rawDN, err := DeriveDeviceNetID(pubA)
	if err != nil {
		t.Fatal(err)
	}
	pemDN, err := DeriveDeviceNetID(spkiPEM)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(pubA)
	wantDN := ids.DeviceNetID("dn_" + hex.EncodeToString(sum[:])[:32])
	if rawDN != wantDN || pemDN != wantDN {
		t.Fatalf("DeriveDeviceNetID mismatch: raw=%s pem=%s want=%s", rawDN, pemDN, wantDN)
	}

	// 2. Forged DeviceNetID != derive(PublicKey) MUST be rejected.
	ch, err := reg.Challenge(ctx, alice, "gpu-box-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Register(ctx, alice, RegisterInput{
		NodeID:      "gpu-box-1",
		ExternalID:  "asset-gpu-01",
		DeviceNetID: "dn_00000000000000000000000000000000",
		PublicKey:   pubA,
		Nonce:       ch.Nonce,
		Signature:   ed25519.Sign(privA, ch.Nonce),
		BootID:      "b1",
		Kind:        KindBYOServer,
	}); !errors.Is(err, ErrDeviceNetIDMismatch) {
		t.Fatalf("expected ErrDeviceNetIDMismatch for forged device_net_id, got %v", err)
	}

	// 3. Valid dual-anchor registration with ExternalID, Labels, Capabilities.
	ch2, _ := reg.Challenge(ctx, alice, "gpu-box-1")
	nodeA, err := reg.Register(ctx, alice, RegisterInput{
		NodeID:       "gpu-box-1",
		ExternalID:   "asset-gpu-01",
		DeviceNetID:  wantDN,
		PublicKey:    pubA,
		Nonce:        ch2.Nonce,
		Signature:    ed25519.Sign(privA, ch2.Nonce),
		BootID:       "b1",
		Kind:         KindBYOServer,
		Capabilities: []string{"dsh.v2", "tcp", " dsh.v2 ", "custom.gpu"},
		Labels:       map[string]string{"env": "prod", "tier": "gpu"},
	})
	if err != nil {
		t.Fatalf("Register valid dual-anchor: %v", err)
	}
	if nodeA.ExternalID != "asset-gpu-01" || len(nodeA.Capabilities) != 3 || nodeA.Labels["env"] != "prod" {
		t.Fatalf("unexpected registered node metadata: %+v", nodeA)
	}

	// 4. Anti-hijack: Bob cannot register a different NodeID reusing Alice's public key / DeviceNetID.
	chHijack, _ := reg.Challenge(ctx, bob, "bob-spoof")
	if _, err := reg.Register(ctx, bob, RegisterInput{
		NodeID:      "bob-spoof",
		DeviceNetID: wantDN,
		PublicKey:   pubA,
		Nonce:       chHijack.Nonce,
		Signature:   ed25519.Sign(privA, chHijack.Nonce),
		BootID:      "b-spoof",
		Kind:        KindDesktop,
	}); !errors.Is(err, ErrScopeViolation) {
		t.Fatalf("expected ErrScopeViolation on DeviceNetID hijack attempt, got %v", err)
	}

	// 5. Register Bob's desktop with ExternalID; verify BatchGet cross-user for admin vs scoped for user.
	pubB, privB, _ := ed25519.GenerateKey(rand.Reader)
	chB, _ := reg.Challenge(ctx, bob, "bob-lap")
	if _, err := reg.Register(ctx, bob, RegisterInput{
		NodeID:     "bob-lap",
		ExternalID: "asset-bob-02",
		PublicKey:  pubB,
		Nonce:      chB.Nonce,
		Signature:  ed25519.Sign(privB, chB.Nonce),
		BootID:     "b-bob",
		Kind:       KindDesktop,
	}); err != nil {
		t.Fatalf("Bob register: %v", err)
	}

	adminBatch, err := reg.BatchGet(ctx, admin, BatchQuery{ExternalIDs: []ids.ExternalID{"asset-gpu-01", "asset-bob-02"}})
	if err != nil || len(adminBatch) != 2 {
		t.Fatalf("admin cross-user BatchGet expected 2 nodes, got %d err=%v", len(adminBatch), err)
	}
	bobBatch, err := reg.BatchGet(ctx, bob, BatchQuery{ExternalIDs: []ids.ExternalID{"asset-gpu-01", "asset-bob-02"}})
	if err != nil || len(bobBatch) != 1 || bobBatch[0].Key.NodeID != "bob-lap" {
		t.Fatalf("bob scoped BatchGet expected only bob-lap, got %+v err=%v", bobBatch, err)
	}

	// 6. Revoked sandbox nodes are hidden by default in List.
	if err := reg.UpsertSandboxNode(ctx, Node{
		Key:      ids.NodeKey{Owner: alice.Owner(), NodeID: "sb-revoked"},
		Kind:     KindCloudSandbox,
		Presence: PresenceOffline,
		SandboxRef: &SandboxRef{
			SandboxID: "sb-revoked",
			Pool:      "shared",
			Intent:    IntentRevoked,
		},
	}); err != nil {
		t.Fatal(err)
	}
	aliceList, err := reg.List(ctx, alice, ListFilter{})
	if err != nil || len(aliceList) != 1 || aliceList[0].Key.NodeID != "gpu-box-1" {
		t.Fatalf("expected List to omit IntentRevoked sandbox, got %+v err=%v", aliceList, err)
	}

	// 7. SetBanned by non-admin fails; by admin succeeds and rejects Challenge & Heartbeat.
	if _, err := reg.SetBanned(ctx, alice, nodeA.Key, true); !errors.Is(err, auth.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for non-admin ban, got %v", err)
	}
	bannedHookCalled := false
	reg.SetBanHook(func(_ context.Context, n Node) {
		if n.Banned && n.Key == nodeA.Key {
			bannedHookCalled = true
		}
	})
	bannedNode, err := reg.SetBanned(ctx, admin, nodeA.Key, true)
	if err != nil || !bannedNode.Banned || bannedNode.Presence != PresenceOffline || !bannedHookCalled {
		t.Fatalf("SetBanned failed: node=%+v hook=%v err=%v", bannedNode, bannedHookCalled, err)
	}
	if _, err := reg.Challenge(ctx, alice, "gpu-box-1"); !errors.Is(err, ErrBanned) {
		t.Fatalf("expected ErrBanned on Challenge for banned node, got %v", err)
	}
	if _, err := reg.Heartbeat(ctx, alice, "gpu-box-1", "b1"); !errors.Is(err, ErrBanned) {
		t.Fatalf("expected ErrBanned on Heartbeat for banned node, got %v", err)
	}

	// 8. Delete invokes DeleteHook and removes node.
	delHookCalled := false
	reg.SetDeleteHook(func(_ context.Context, n Node) {
		if n.Key == nodeA.Key {
			delHookCalled = true
		}
	})
	if err := reg.Delete(ctx, admin, nodeA.Key); err != nil || !delHookCalled {
		t.Fatalf("Delete failed: hook=%v err=%v", delHookCalled, err)
	}
	if _, err := reg.Get(ctx, nodeA.Key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after Delete, got %v", err)
	}
}
