package mesh

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"strings"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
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

// DeriveDeviceNetID deterministically derives the canonical cryptographic DeviceNetID
// (`dn_<sha256(rawPub)[:32]>`) from a device public key.
//
// For Ed25519 (raw 32-byte or PKIX DER/PEM), rawPub is the 32-byte Ed25519 key, matching
// packages/harness-mesh/harness-shared/src/device-identity.ts byte-for-byte.
// For ECDSA PKIX keys, rawPub is the canonical PKIX DER bytes.
func DeriveDeviceNetID(publicKey []byte) (ids.DeviceNetID, error) {
	if len(publicKey) == 0 {
		return "", fmt.Errorf("%w: empty public key", ErrDeviceNetIDMismatch)
	}
	var canonical []byte
	if len(publicKey) == ed25519.PublicKeySize {
		canonical = publicKey
	} else {
		der := publicKey
		if block, _ := pem.Decode(publicKey); block != nil {
			der = block.Bytes
		}
		parsed, err := x509.ParsePKIXPublicKey(der)
		if err != nil {
			return "", fmt.Errorf("%w: unsupported public key format", ErrDeviceNetIDMismatch)
		}
		switch k := parsed.(type) {
		case ed25519.PublicKey:
			canonical = []byte(k)
		case *ecdsa.PublicKey:
			canonical = der
		default:
			return "", fmt.Errorf("%w: unsupported key type %T", ErrDeviceNetIDMismatch, parsed)
		}
	}
	sum := sha256.Sum256(canonical)
	return ids.DeviceNetID("dn_" + hex.EncodeToString(sum[:])[:32]), nil
}

// VerifyDeviceNetID verifies that claimed matches DeriveDeviceNetID(publicKey).
// When claimed is empty, the derived DeviceNetID is returned.
func VerifyDeviceNetID(publicKey []byte, claimed ids.DeviceNetID) (ids.DeviceNetID, error) {
	derived, err := DeriveDeviceNetID(publicKey)
	if err != nil {
		return "", err
	}
	trimmed := ids.DeviceNetID(strings.TrimSpace(string(claimed)))
	if trimmed == "" {
		return derived, nil
	}
	if trimmed != derived {
		return "", fmt.Errorf("%w: claimed %q != derived %q", ErrDeviceNetIDMismatch, trimmed, derived)
	}
	return derived, nil
}
