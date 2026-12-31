// Package secret provides the Secret value type: in-memory only, redacted in
// fmt, %v, %s, %q and JSON. All tokens (gatekeeper / supervisor / internal /
// access tokens / TURN shared secrets) MUST be carried as Secret.
package secret

import "context"

// Redacted is the only textual representation a Secret ever has.
const Redacted = "[REDACTED]"

// DefaultTokenBytes is the size of generated slot tokens (crypto/rand).
const DefaultTokenBytes = 32

// Secret holds sensitive bytes. The zero value is an empty secret.
type Secret struct {
	b []byte
}

// String implements fmt.Stringer and always returns Redacted.
func (Secret) String() string { return Redacted }

// GoString implements fmt.GoStringer and always returns Redacted.
func (Secret) GoString() string { return Redacted }

// MarshalJSON always serializes as the Redacted string.
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"` + Redacted + `"`), nil }

// Generator creates new random secrets (implementation: crypto/rand, Stage 2B).
type Generator interface {
	Generate(ctx context.Context, nBytes int) (Secret, error)
}

// Revealer is the only sanctioned way to obtain the raw bytes. Implementations
// live next to the code that must write the secret to a pipe/socket (fd3,
// supervisor control channel) so that every reveal site is greppable.
type Revealer interface {
	Reveal(s Secret) []byte
	FromBytes(b []byte) Secret
}
