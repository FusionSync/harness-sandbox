package mesh

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"fmt"
)

// DefaultProofVerifier verifies Ed25519 (raw 32-byte or PKIX) and ECDSA P-256 (PKIX) signatures.
type DefaultProofVerifier struct{}

// NewProofVerifier creates the default public-key ProofVerifier.
func NewProofVerifier() ProofVerifier {
	return DefaultProofVerifier{}
}

// Verify checks that signature is a valid signature by publicKey over nonce.
func (DefaultProofVerifier) Verify(publicKey, nonce, signature []byte) error {
	if len(publicKey) == 0 || len(nonce) == 0 || len(signature) == 0 {
		return ErrBadProof
	}

	// Fast path: raw 32-byte Ed25519 public key.
	if len(publicKey) == ed25519.PublicKeySize {
		if ed25519.Verify(ed25519.PublicKey(publicKey), nonce, signature) {
			return nil
		}
		return ErrBadProof
	}

	// Try PEM-wrapped or raw DER PKIX public key.
	der := publicKey
	if block, _ := pem.Decode(publicKey); block != nil {
		der = block.Bytes
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return fmt.Errorf("%w: unsupported public key format", ErrBadProof)
	}
	switch k := parsed.(type) {
	case ed25519.PublicKey:
		if ed25519.Verify(k, nonce, signature) {
			return nil
		}
		return ErrBadProof
	case *ecdsa.PublicKey:
		sum := sha256.Sum256(nonce)
		if ecdsa.VerifyASN1(k, sum[:], signature) {
			return nil
		}
		return ErrBadProof
	default:
		return fmt.Errorf("%w: unsupported key type %T", ErrBadProof, parsed)
	}
}
