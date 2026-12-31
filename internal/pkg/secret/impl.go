package secret

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
)

// Errors returned by secret helpers.
var (
	ErrInvalidLength = errors.New("secret: length must be positive")
)

// IsZero reports whether the secret is empty.
func (s Secret) IsZero() bool {
	return len(s.b) == 0
}

// Len returns the number of underlying bytes without revealing them.
func (s Secret) Len() int {
	return len(s.b)
}

// Equal performs a constant-time equality comparison against another Secret.
func (s Secret) Equal(other Secret) bool {
	return subtle.ConstantTimeCompare(s.b, other.b) == 1
}

// EqualBytes performs a constant-time comparison against raw bytes.
func (s Secret) EqualBytes(raw []byte) bool {
	return subtle.ConstantTimeCompare(s.b, raw) == 1
}

// MarshalText always serializes as Redacted.
func (Secret) MarshalText() ([]byte, error) {
	return []byte(Redacted), nil
}

// LogValue ensures log/slog never leaks secret bytes.
func (Secret) LogValue() slog.Value {
	return slog.StringValue(Redacted)
}

// Zeroize overwrites a byte slice in place with zeroes.
func Zeroize(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// CryptoGenerator generates cryptographically random secrets using crypto/rand.
// Each generated secret contains nBytes of CSPRNG entropy hex-encoded as ASCII
// bytes so it is safe in HTTP headers, JSON payloads, and fd3 transfers.
type CryptoGenerator struct{}

// NewGenerator returns the standard CSPRNG token generator.
func NewGenerator() Generator {
	return CryptoGenerator{}
}

// Generate reads nBytes from crypto/rand and returns the hex-encoded Secret.
func (CryptoGenerator) Generate(ctx context.Context, nBytes int) (Secret, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return Secret{}, err
		}
	}
	if nBytes <= 0 {
		return Secret{}, fmt.Errorf("%w: %d", ErrInvalidLength, nBytes)
	}
	raw := make([]byte, nBytes)
	if _, err := rand.Read(raw); err != nil {
		return Secret{}, fmt.Errorf("secret: crypto/rand read: %w", err)
	}
	encoded := make([]byte, hex.EncodedLen(len(raw)))
	hex.Encode(encoded, raw)
	Zeroize(raw)
	return Secret{b: encoded}, nil
}

// DirectRevealer is the standard Revealer implementation.
// It makes defensive copies in both directions so callers cannot mutate
// the internal slice of a Secret.
type DirectRevealer struct{}

// NewRevealer returns a Revealer that performs defensive copies.
func NewRevealer() Revealer {
	return DirectRevealer{}
}

// Reveal returns a copy of the secret's raw bytes.
func (DirectRevealer) Reveal(s Secret) []byte {
	if len(s.b) == 0 {
		return nil
	}
	out := make([]byte, len(s.b))
	copy(out, s.b)
	return out
}

// FromBytes constructs a Secret from a defensive copy of b.
func (DirectRevealer) FromBytes(b []byte) Secret {
	if len(b) == 0 {
		return Secret{}
	}
	cp := make([]byte, len(b))
	copy(cp, b)
	return Secret{b: cp}
}
