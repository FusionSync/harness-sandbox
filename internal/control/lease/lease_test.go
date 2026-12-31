package lease

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

func TestMemoryStoreMonotonicEpochAndCAS(t *testing.T) {
	fakeClk := clock.NewFake(time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC))
	st := NewMemoryStore(fakeClk)
	ctx := context.Background()

	// Holder A acquires epoch 1.
	l1, err := st.Acquire(ctx, "sb-1", "pod-a", 30*time.Second)
	if err != nil || l1.Epoch != 1 || l1.Holder != "pod-a" {
		t.Fatalf("unexpected l1: %+v err=%v", l1, err)
	}

	// Holder B cannot acquire while A holds unexpired lease.
	if _, err := st.Acquire(ctx, "sb-1", "pod-b", 30*time.Second); !errors.Is(err, ErrHeld) {
		t.Fatalf("expected ErrHeld, got %v", err)
	}

	// Same holder renews idempotently without bumping epoch.
	l1b, err := st.Renew(ctx, l1, 30*time.Second)
	if err != nil || l1b.Epoch != 1 {
		t.Fatalf("Renew failed: %+v err=%v", l1b, err)
	}

	// Expire lease; Holder B takes over with epoch 2.
	fakeClk.Advance(31 * time.Second)
	l2, err := st.Acquire(ctx, "sb-1", "pod-b", 30*time.Second)
	if err != nil || l2.Epoch != 2 || l2.Holder != "pod-b" {
		t.Fatalf("expected takeover epoch 2, got %+v err=%v", l2, err)
	}

	// Stale holder A trying to Renew or Release must get ErrStaleEpoch.
	if _, err := st.Renew(ctx, l1, 30*time.Second); !errors.Is(err, ErrStaleEpoch) {
		t.Fatalf("expected ErrStaleEpoch on stale renew, got %v", err)
	}
	if err := st.Release(ctx, l1); !errors.Is(err, ErrStaleEpoch) {
		t.Fatalf("expected ErrStaleEpoch on stale release, got %v", err)
	}

	// Holder B releases; next acquire (even by pod-b) bumps to epoch 3.
	if err := st.Release(ctx, l2); err != nil {
		t.Fatalf("Release l2: %v", err)
	}
	l3, err := st.Acquire(ctx, "sb-1", "pod-b", 30*time.Second)
	if err != nil || l3.Epoch != 3 {
		t.Fatalf("expected epoch 3 after release, got %+v err=%v", l3, err)
	}

	// Preempt transfers to pod-c with epoch 4.
	l4, err := st.Preempt(ctx, "sb-1", "pod-c", 30*time.Second)
	if err != nil || l4.Epoch != 4 || l4.Holder != "pod-c" {
		t.Fatalf("expected preempt epoch 4, got %+v err=%v", l4, err)
	}
}

func TestMemoryStoreNamedLock(t *testing.T) {
	fakeClk := clock.NewFake(time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC))
	st := NewMemoryStore(fakeClk)
	ctx := context.Background()

	unlock, err := st.Lock(ctx, "node:t1/u1/n1", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Lock(ctx, "node:t1/u1/n1", 5*time.Second); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("expected ErrLockHeld, got %v", err)
	}
	if err := unlock(ctx); err != nil {
		t.Fatal(err)
	}
	unlock2, err := st.Lock(ctx, "node:t1/u1/n1", 5*time.Second)
	if err != nil {
		t.Fatalf("expected lock to succeed after unlock: %v", err)
	}
	_ = unlock2(ctx)
}
