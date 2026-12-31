package controlv1

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"
)

// Webhook verification sentinel errors.
var (
	ErrInvalidWebhookSignature = errors.New("controlv1: invalid webhook signature")
	ErrWebhookTimestampSkew    = errors.New("controlv1: webhook timestamp outside allowed window")
)

// HMACWebhookVerifier implements WebhookVerifier using HMAC-SHA256.
type HMACWebhookVerifier struct {
	secret  []byte
	maxSkew time.Duration
	nowFn   func() time.Time
}

// NewWebhookVerifier builds an HMACWebhookVerifier. If maxSkew <= 0, 5 minutes is used.
func NewWebhookVerifier(secret []byte, maxSkew time.Duration) *HMACWebhookVerifier {
	cp := make([]byte, len(secret))
	copy(cp, secret)
	if maxSkew <= 0 {
		maxSkew = 5 * time.Minute
	}
	return &HMACWebhookVerifier{
		secret:  cp,
		maxSkew: maxSkew,
		nowFn:   time.Now,
	}
}

// Verify checks the timestamp freshness and HMAC-SHA256 signature and decodes WebhookEvent.
func (v *HMACWebhookVerifier) Verify(id, timestamp, signature string, body []byte) (WebhookEvent, error) {
	if timestamp == "" || signature == "" {
		return WebhookEvent{}, ErrInvalidWebhookSignature
	}
	tsUnix, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return WebhookEvent{}, ErrInvalidWebhookSignature
	}
	if v.maxSkew > 0 {
		skew := math.Abs(v.nowFn().UTC().Sub(time.Unix(tsUnix, 0).UTC()).Seconds())
		if skew > v.maxSkew.Seconds() {
			return WebhookEvent{}, ErrWebhookTimestampSkew
		}
	}

	mac := hmac.New(sha256.New, v.secret)
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(signature)) {
		return WebhookEvent{}, ErrInvalidWebhookSignature
	}

	var ev WebhookEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		return WebhookEvent{}, fmt.Errorf("controlv1: decode webhook event: %w", err)
	}
	if ev.ID == "" {
		ev.ID = id
	}
	return ev, nil
}
