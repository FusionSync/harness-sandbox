package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
)

// AuthConfigCipher encrypts and decrypts relay_endpoints.auth_config using AES-256-GCM.
type AuthConfigCipher struct {
	key [32]byte
}

// NewAuthConfigCipher derives a 256-bit key from rawKey using SHA-256.
// If rawKey is empty, an ephemeral random 256-bit key is generated.
func NewAuthConfigCipher(rawKey []byte) (*AuthConfigCipher, error) {
	c := &AuthConfigCipher{}
	if len(rawKey) == 0 {
		if _, err := io.ReadFull(rand.Reader, c.key[:]); err != nil {
			return nil, fmt.Errorf("store: generate cipher key: %w", err)
		}
		return c, nil
	}
	c.key = sha256.Sum256(rawKey)
	return c, nil
}

// Encrypt encrypts plaintext into nonce||ciphertext. Empty input returns nil.
func (c *AuthConfigCipher) Encrypt(plaintext []byte) ([]byte, error) {
	if len(plaintext) == 0 {
		return nil, nil
	}
	block, err := aes.NewCipher(c.key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plaintext, nil), nil
}

// Decrypt decrypts nonce||ciphertext back to plaintext. Empty input returns nil.
func (c *AuthConfigCipher) Decrypt(blob []byte) ([]byte, error) {
	if len(blob) == 0 {
		return nil, nil
	}
	block, err := aes.NewCipher(c.key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(blob) < gcm.NonceSize() {
		return nil, errors.New("store: ciphertext too short")
	}
	nonce := blob[:gcm.NonceSize()]
	ciphertext := blob[gcm.NonceSize():]
	return gcm.Open(nil, nonce, ciphertext, nil)
}
