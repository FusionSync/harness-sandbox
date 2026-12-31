package mesh

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
)

var (
	ErrBadProof            = errors.New("mesh: invalid challenge signature proof")
	ErrDeviceNetIDMismatch = errors.New("mesh: device_net_id does not match derive(public_key)")
)

// ExtractRawEd25519PublicKey extracts the canonical 32-byte raw Ed25519 public key
// from raw bytes, PKIX DER, or PEM-encoded Ed25519 public key.
func ExtractRawEd25519PublicKey(publicKey []byte) ([]byte, error) {
	if len(publicKey) == 0 {
		return nil, fmt.Errorf("%w: empty public key", ErrDeviceNetIDMismatch)
	}
	if len(publicKey) == ed25519.PublicKeySize {
		cp := make([]byte, ed25519.PublicKeySize)
		copy(cp, publicKey)
		return cp, nil
	}
	der := publicKey
	if block, _ := pem.Decode(publicKey); block != nil {
		der = block.Bytes
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, fmt.Errorf("%w: unsupported Ed25519 public key format", ErrDeviceNetIDMismatch)
	}
	k, ok := parsed.(ed25519.PublicKey)
	if !ok || len(k) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: only 32-byte Ed25519 public keys are supported", ErrDeviceNetIDMismatch)
	}
	cp := make([]byte, ed25519.PublicKeySize)
	copy(cp, k)
	return cp, nil
}

// DeriveDeviceNetID deterministically derives `dn_<sha256(raw32BPub)[:32]>`
// matching packages/harness-mesh/harness-shared/src/device-identity.ts byte-for-byte.
func DeriveDeviceNetID(publicKey []byte) (string, []byte, error) {
	raw, err := ExtractRawEd25519PublicKey(publicKey)
	if err != nil {
		return "", nil, err
	}
	sum := sha256.Sum256(raw)
	return "dn_" + hex.EncodeToString(sum[:])[:32], raw, nil
}

// VerifyDeviceNetID enforces that claimed (if non-empty) equals derive(public_key).
func VerifyDeviceNetID(publicKey []byte, claimed string) (string, []byte, error) {
	derived, raw, err := DeriveDeviceNetID(publicKey)
	if err != nil {
		return "", nil, err
	}
	trimmed := strings.TrimSpace(claimed)
	if trimmed != "" && trimmed != derived {
		return "", nil, fmt.Errorf("%w: claimed %q != derived %q", ErrDeviceNetIDMismatch, trimmed, derived)
	}
	return derived, raw, nil
}

// VerifyEd25519Proof verifies that signature is a valid Ed25519 signature by rawPub over nonce.
func VerifyEd25519Proof(rawPub, nonce, signature []byte) error {
	if len(rawPub) != ed25519.PublicKeySize || len(nonce) == 0 || len(signature) != ed25519.SignatureSize {
		return ErrBadProof
	}
	if !ed25519.Verify(ed25519.PublicKey(rawPub), nonce, signature) {
		return ErrBadProof
	}
	return nil
}

// DecodeFlexibleBytes decodes base64, rawurl base64, hex, or PEM strings into bytes.
func DecodeFlexibleBytes(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if strings.HasPrefix(raw, "-----BEGIN ") {
		return []byte(raw), nil
	}
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil {
		return b, nil
	}
	if b, err := base64.RawURLEncoding.DecodeString(raw); err == nil {
		return b, nil
	}
	if b, err := hex.DecodeString(raw); err == nil {
		return b, nil
	}
	return []byte(raw), nil
}
