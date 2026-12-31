package grant

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

// Ed25519Signer implements Signer using compact Ed25519-signed tokens.
type Ed25519Signer struct {
	pub  ed25519.PublicKey
	priv ed25519.PrivateKey
	clk  clock.Clock
}

// NewEd25519Signer builds an Ed25519Signer. If priv is nil, an ephemeral key pair is generated.
func NewEd25519Signer(pub ed25519.PublicKey, priv ed25519.PrivateKey, clk clock.Clock) (*Ed25519Signer, error) {
	if clk == nil {
		clk = clock.Real()
	}
	if len(priv) == 0 {
		var err error
		pub, priv, err = ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, fmt.Errorf("grant: generate ed25519 key: %w", err)
		}
	}
	return &Ed25519Signer{pub: pub, priv: priv, clk: clk}, nil
}

// PublicKey returns a copy of the Ed25519 verification public key.
func (s *Ed25519Signer) PublicKey() ed25519.PublicKey {
	cp := make(ed25519.PublicKey, len(s.pub))
	copy(cp, s.pub)
	return cp
}

// Sign encodes and signs TicketClaims.
func (s *Ed25519Signer) Sign(c TicketClaims) (string, error) {
	hdr, err := json.Marshal(struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}{Alg: "EdDSA", Typ: "harness-grant"})
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	input := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(body)
	sig := ed25519.Sign(s.priv, []byte(input))
	return input + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// Verify verifies the signature and expiration of a role ticket token.
func (s *Ed25519Signer) Verify(token string) (TicketClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return TicketClaims{}, ErrInvalidToken
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return TicketClaims{}, ErrInvalidToken
	}
	input := []byte(parts[0] + "." + parts[1])
	if !ed25519.Verify(s.pub, input, sig) {
		return TicketClaims{}, ErrInvalidToken
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return TicketClaims{}, ErrInvalidToken
	}
	var claims TicketClaims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return TicketClaims{}, ErrInvalidToken
	}
	if !claims.ExpiresAt.IsZero() && !s.clk.Now().UTC().Before(claims.ExpiresAt) {
		return TicketClaims{}, ErrInvalidToken
	}
	return claims, nil
}
