package webhook

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/controlv1"
)

func TestAsyncDispatcherSignsAndRetries(t *testing.T) {
	rev := secret.NewRevealer()
	key := rev.FromBytes([]byte("webhook-signing-secret"))
	signer := NewHMACSigner(key, rev)

	var attempts atomic.Int32
	delivered := make(chan struct{}, 1)
	var gotSig, gotTS string
	var gotBody []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			http.Error(w, "temporary error", http.StatusServiceUnavailable)
			return
		}
		gotSig = r.Header.Get(controlv1.HeaderWebhookSignature)
		gotTS = r.Header.Get(controlv1.HeaderWebhookTimestamp)
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
		delivered <- struct{}{}
	}))
	defer srv.Close()

	disp := NewDispatcher(DispatcherConfig{
		Targets:     []Target{{URL: srv.URL, Secret: key}},
		MaxAttempts: 3,
		BaseBackoff: 10 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = disp.Run(ctx) }()

	err := disp.Emit(ctx, controlv1.WebhookEvent{
		Type:    controlv1.EventNodeOnline,
		Owner:   controlv1.Owner{TenantID: "t1", UserID: "u1"},
		Subject: "node-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	select {
	case <-delivered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for webhook delivery")
	}

	wantSig, err := signer.Sign(gotTS, gotBody)
	if err != nil {
		t.Fatal(err)
	}
	if gotSig != wantSig {
		t.Fatalf("signature mismatch: got %q want %q", gotSig, wantSig)
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected 2 attempts (1 retry), got %d", attempts.Load())
	}
}
