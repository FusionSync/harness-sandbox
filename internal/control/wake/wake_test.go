package wake

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/scheduler"
	"github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

type memPendingStore struct {
	mu    sync.Mutex
	items map[ids.NodeKey][]Pending
}

func newMemPendingStore() *memPendingStore {
	return &memPendingStore{items: make(map[ids.NodeKey][]Pending)}
}
func (s *memPendingStore) Hold(_ context.Context, target ids.NodeKey, p Pending) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[target] = append(s.items[target], p)
	return nil
}
func (s *memPendingStore) Take(_ context.Context, target ids.NodeKey) ([]Pending, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.items[target]
	delete(s.items, target)
	return out, nil
}
func (s *memPendingStore) Expired(_ context.Context, now time.Time) ([]Pending, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var expired []Pending
	for k, list := range s.items {
		var kept []Pending
		for _, p := range list {
			if !now.Before(p.ExpiresAt) {
				expired = append(expired, p)
			} else {
				kept = append(kept, p)
			}
		}
		if len(kept) == 0 {
			delete(s.items, k)
		} else {
			s.items[k] = kept
		}
	}
	return expired, nil
}

type fakeScheduler struct {
	ensureCalls atomic.Int32
	ensureFn    func(ctx context.Context, id ids.SandboxID) (scheduler.Placement, error)
}

func (f *fakeScheduler) Upsert(_ context.Context, in scheduler.Intent) (scheduler.Intent, error) {
	return in, nil
}
func (f *fakeScheduler) Ensure(ctx context.Context, id ids.SandboxID) (scheduler.Placement, error) {
	f.ensureCalls.Add(1)
	if f.ensureFn != nil {
		return f.ensureFn(ctx, id)
	}
	return scheduler.Placement{SandboxID: id, Pod: "sup-1", Epoch: 2}, nil
}
func (f *fakeScheduler) Suspend(_ context.Context, _ ids.SandboxID) error { return nil }
func (f *fakeScheduler) Stop(_ context.Context, _ ids.SandboxID) error    { return nil }
func (f *fakeScheduler) Revoke(_ context.Context, _ ids.SandboxID) error  { return nil }
func (f *fakeScheduler) Status(_ context.Context, id ids.SandboxID) (scheduler.Observed, error) {
	return scheduler.Observed{SandboxID: id}, nil
}
func (f *fakeScheduler) Snapshot(_ context.Context) ([]scheduler.PodCapacity, error) { return nil, nil }

type recordingRouter struct {
	mu        sync.Mutex
	delivered []signal.Envelope
}

func (r *recordingRouter) Send(_ context.Context, _ auth.Principal, _ signal.Envelope) (signal.SendResult, error) {
	return signal.SendResult{Delivered: true}, nil
}
func (r *recordingRouter) Deliver(_ context.Context, env signal.Envelope) error {
	r.mu.Lock()
	r.delivered = append(r.delivered, env)
	r.mu.Unlock()
	return nil
}
func (r *recordingRouter) SetInterceptor(_ signal.Interceptor) {}

func TestCoordinatorSingleflightHoldAndFlushOnNewBootID(t *testing.T) {
	fakeClk := clock.NewFake(time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC))
	pStore := newMemPendingStore()
	router := &recordingRouter{}
	ensureGate := make(chan struct{})
	sched := &fakeScheduler{
		ensureFn: func(_ context.Context, id ids.SandboxID) (scheduler.Placement, error) {
			<-ensureGate
			return scheduler.Placement{SandboxID: id, Pod: "sup-1", Epoch: 2}, nil
		},
	}

	coord := NewCoordinator(Config{
		Pending:    pStore,
		Scheduler:  sched,
		Router:     router,
		Clock:      fakeClk,
		HoldTTL:    30 * time.Second,
		RetryAfter: 1500 * time.Millisecond,
	})

	owner := ids.Owner{TenantID: "t1", UserID: "u1"}
	target := mesh.Node{
		Key:      ids.NodeKey{Owner: owner, NodeID: "sb-1"},
		Kind:     mesh.KindCloudSandbox,
		Presence: mesh.PresenceSuspended,
		BootID:   "boot-old",
		SandboxRef: &mesh.SandboxRef{
			SandboxID: "sb-1",
			Pool:      "shared",
			Intent:    mesh.IntentActive,
		},
	}

	// Two concurrent signals targeting the suspended sandbox coalesce into 1 Ensure call.
	for i := 0; i < 2; i++ {
		v, err := coord.Intercept(context.Background(), signal.Envelope{
			ID:      "sig-" + string(rune('1'+i)),
			From:    ids.NodeKey{Owner: owner, NodeID: "desk-1"},
			To:      target.Key,
			Kind:    "offer",
			Payload: json.RawMessage(`{"sdp":"offer"}`),
		}, target)
		if err != nil {
			t.Fatal(err)
		}
		if v.Decision != signal.DecisionHold || v.RetryAfter != 1500*time.Millisecond {
			t.Fatalf("unexpected verdict: %+v", v)
		}
	}

	close(ensureGate)
	// Wait briefly for goroutine to invoke Ensure.
	deadline := time.Now().Add(time.Second)
	for sched.ensureCalls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if sched.ensureCalls.Load() != 1 {
		t.Fatalf("expected singleflight 1 Ensure call, got %d", sched.ensureCalls.Load())
	}

	// Ready with OLD bootId must NOT flush.
	if err := coord.OnReady(context.Background(), mesh.ReadyEvent{Key: target.Key, BootID: "boot-old", At: fakeClk.Now()}); err != nil {
		t.Fatal(err)
	}
	if len(router.delivered) != 0 {
		t.Fatalf("expected 0 deliveries for stale boot_id, got %d", len(router.delivered))
	}

	// Ready with NEW bootId flushes both held envelopes rebound to boot-new.
	if err := coord.OnReady(context.Background(), mesh.ReadyEvent{Key: target.Key, BootID: "boot-new", At: fakeClk.Now()}); err != nil {
		t.Fatal(err)
	}
	if len(router.delivered) != 2 {
		t.Fatalf("expected 2 flushed deliveries, got %d", len(router.delivered))
	}
	for _, env := range router.delivered {
		if env.TargetBootID != "boot-new" {
			t.Fatalf("expected rebound TargetBootID=boot-new, got %q", env.TargetBootID)
		}
	}
}
