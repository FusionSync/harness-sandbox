package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
)

// HMACSigner computes hex(HMAC-SHA256(secret, timestamp + "." + body)).
type HMACSigner struct {
	key      secret.Secret
	revealer secret.Revealer
}

// NewHMACSigner creates a Signer using key.
func NewHMACSigner(key secret.Secret, rev secret.Revealer) *HMACSigner {
	if rev == nil {
		rev = secret.NewRevealer()
	}
	return &HMACSigner{key: key, revealer: rev}
}

// Sign computes the hex-encoded HMAC-SHA256 delivery signature.
func (s *HMACSigner) Sign(timestamp string, body []byte) (string, error) {
	if s.key.IsZero() {
		return "", fmt.Errorf("webhook: empty signing secret")
	}
	raw := s.revealer.Reveal(s.key)
	defer secret.Zeroize(raw)
	mac := hmac.New(sha256.New, raw)
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil)), nil
}
