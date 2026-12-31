package lease

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestRedisManagerIntegration(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_URL")
	if addr == "" {
		t.Skip("TEST_REDIS_URL not set; skipping real go-redis/v9 integration test")
	}

	ctx := context.Background()
	prefix := "harness_test_" + time.Now().UTC().Format("150405.000000")
	mgr, err := NewRedisManager(RedisConfig{
		URL:       addr,
		KeyPrefix: prefix,
	})
	if err != nil {
		t.Fatalf("NewRedisManager: %v", err)
	}
	defer mgr.Close()

	if err := mgr.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	// 1. Single-writer lease acquire, contention, renew, release, and epoch bump on re-acquire.
	l1, err := mgr.Acquire(ctx, "inst-1", "host-a", 2*time.Second)
	if err != nil || l1.Epoch != 1 {
		t.Fatalf("Acquire #1: lease=%+v err=%v", l1, err)
	}
	if _, err := mgr.Acquire(ctx, "inst-1", "host-b", 2*time.Second); err != ErrHeld {
		t.Fatalf("expected ErrHeld for host-b, got %v", err)
	}
	l1Renew, err := mgr.Renew(ctx, l1, 2*time.Second)
	if err != nil || l1Renew.Epoch != 1 {
		t.Fatalf("Renew: %+v err=%v", l1Renew, err)
	}
	if err := mgr.Release(ctx, l1Renew); err != nil {
		t.Fatalf("Release: %v", err)
	}
	l2, err := mgr.Acquire(ctx, "inst-1", "host-b", 2*time.Second)
	if err != nil || l2.Epoch != 2 {
		t.Fatalf("Acquire #2 should bump epoch to 2: lease=%+v err=%v", l2, err)
	}
	_ = mgr.Release(ctx, l2)

	// 2. Distributed mutex Lock/Unlock.
	unlock, err := mgr.Lock(ctx, "node-reg", 2*time.Second)
	if err != nil {
		t.Fatalf("Lock: %v", err)
	}
	if _, err := mgr.Lock(ctx, "node-reg", 2*time.Second); err != ErrHeld {
		t.Fatalf("expected ErrHeld on contested lock, got %v", err)
	}
	if err := unlock(ctx); err != nil {
		t.Fatalf("Unlock: %v", err)
	}

	// 3. Node presence + endpoints TTL cache.
	if err := mgr.SetPresence(ctx, "node-123", PresenceState{
		Presence:  "online",
		BootID:    "boot-1",
		Endpoints: []string{"/ip4/127.0.0.1/tcp/4001"},
	}, 5*time.Second); err != nil {
		t.Fatalf("SetPresence: %v", err)
	}
	st, ok, err := mgr.GetPresence(ctx, "node-123")
	if err != nil || !ok || st.Presence != "online" || st.BootID != "boot-1" || len(st.Endpoints) != 1 {
		t.Fatalf("GetPresence unexpected: ok=%v st=%+v err=%v", ok, st, err)
	}

	// 4. One-time pairing code atomic Take.
	if err := mgr.SetPairingCode(ctx, "PAIR-1234", []byte(`{"uid":"u1"}`), 30*time.Second); err != nil {
		t.Fatalf("SetPairingCode: %v", err)
	}
	raw, ok, err := mgr.TakePairingCode(ctx, "PAIR-1234")
	if err != nil || !ok || string(raw) != `{"uid":"u1"}` {
		t.Fatalf("TakePairingCode #1 failed: ok=%v raw=%q err=%v", ok, string(raw), err)
	}
	if _, ok, err := mgr.TakePairingCode(ctx, "PAIR-1234"); err != nil || ok {
		t.Fatalf("TakePairingCode #2 must be single-use: ok=%v err=%v", ok, err)
	}
}
