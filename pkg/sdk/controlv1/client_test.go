package controlv1

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"testing"
	"time"
)

func TestHMACWebhookVerifier(t *testing.T) {
	sec := []byte("top-secret-webhook")
	now := time.Now().UTC()
	ts := strconv.FormatInt(now.Unix(), 10)
	ev := WebhookEvent{
		ID:         "evt_1",
		Type:       EventSandboxStateChanged,
		OccurredAt: now,
		Owner:      Owner{TenantID: "t1", UserID: "u1"},
		Subject:    "sb-1",
	}
	body, _ := json.Marshal(ev)
	mac := hmac.New(sha256.New, sec)
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	sig := hex.EncodeToString(mac.Sum(nil))

	v := NewWebhookVerifier(sec, 5*time.Minute)
	got, err := v.Verify(ev.ID, ts, sig, body)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if got.Subject != "sb-1" || got.Type != EventSandboxStateChanged {
		t.Fatalf("unexpected event: %+v", got)
	}

	if _, err := v.Verify(ev.ID, ts, "deadbeef", body); err != ErrInvalidWebhookSignature {
		t.Fatalf("expected ErrInvalidWebhookSignature, got %v", err)
	}
}
