package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
)

// ErrInvalidPairingCode is returned when a pairing code is unknown, used, or expired.
var ErrInvalidPairingCode = errors.New("auth: invalid or expired pairing code")

// APIKeyEntry maps a secret API key to its normalized Principal.
type APIKeyEntry struct {
	Key       secret.Secret
	Principal Principal
}

// PairingCode represents a short-lived one-time code for `--pair` edge enrollment.
type PairingCode struct {
	Code      string
	Owner     ids.Owner
	Roles     []string
	ExpiresAt time.Time
}

// BuiltinOption configures BuiltinProvider.
type BuiltinOption func(*BuiltinProvider)

// WithClock injects a clock.Clock.
func WithClock(clk clock.Clock) BuiltinOption {
	return func(b *BuiltinProvider) {
		if clk != nil {
			b.clk = clk
		}
	}
}

// WithEd25519Key sets a fixed Ed25519 signing key pair.
func WithEd25519Key(pub ed25519.PublicKey, priv ed25519.PrivateKey) BuiltinOption {
	return func(b *BuiltinProvider) {
		b.pubKey = pub
		b.privKey = priv
	}
}

// WithHMACSecret configures an additional HMAC-SHA256 signing/verification secret.
func WithHMACSecret(s secret.Secret) BuiltinOption {
	return func(b *BuiltinProvider) {
		b.hmacSecret = s
	}
}

// WithRevealer injects a secret.Revealer.
func WithRevealer(rev secret.Revealer) BuiltinOption {
	return func(b *BuiltinProvider) {
		if rev != nil {
			b.revealer = rev
		}
	}
}

// BuiltinProvider implements Provider and TokenIssuer using constant-time API keys
// for service-to-service calls and Ed25519 (plus optional HS256) JWTs for edge nodes.
type BuiltinProvider struct {
	clk        clock.Clock
	revealer   secret.Revealer
	pubKey     ed25519.PublicKey
	privKey    ed25519.PrivateKey
	hmacSecret secret.Secret

	mu       sync.RWMutex
	apiKeys  []APIKeyEntry
	pairings map[string]PairingCode
}

// NewBuiltinProvider constructs a BuiltinProvider. If no Ed25519 key is provided,
// an ephemeral key pair is generated via crypto/rand.
func NewBuiltinProvider(opts ...BuiltinOption) (*BuiltinProvider, error) {
	b := &BuiltinProvider{
		clk:      clock.Real(),
		revealer: secret.NewRevealer(),
		pairings: make(map[string]PairingCode),
	}
	for _, opt := range opts {
		opt(b)
	}
	if len(b.privKey) == 0 {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, fmt.Errorf("auth: generate ed25519 key: %w", err)
		}
		b.pubKey = pub
		b.privKey = priv
	}
	return b, nil
}

// Name implements Provider.
func (b *BuiltinProvider) Name() string { return string(KindBuiltin) }

// PublicKey returns the Ed25519 public key used to verify issued JWTs.
func (b *BuiltinProvider) PublicKey() ed25519.PublicKey {
	cp := make(ed25519.PublicKey, len(b.pubKey))
	copy(cp, b.pubKey)
	return cp
}

// AddAPIKey registers a service or user API key in memory.
func (b *BuiltinProvider) AddAPIKey(key secret.Secret, p Principal) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.apiKeys = append(b.apiKeys, APIKeyEntry{Key: key, Principal: p})
}

// LoadAPIKeysFile loads API keys from a JSON array or line-based key=tenant:user:role file.
func (b *BuiltinProvider) LoadAPIKeysFile(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("auth: read api keys file: %w", err)
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var entries []struct {
			Key         string         `json:"key"`
			TenantID    string         `json:"tenantId"`
			UserID      string         `json:"userId"`
			Subject     string         `json:"subject"`
			Roles       []string       `json:"roles"`
			Groups      []string       `json:"groups"`
			DisplayMeta map[string]any `json:"displayMeta"`
			Attrs       map[string]any `json:"attrs"`
		}
		if err := json.Unmarshal(raw, &entries); err != nil {
			return fmt.Errorf("auth: parse api keys json: %w", err)
		}
		for _, e := range entries {
			if e.Key == "" {
				continue
			}
			subj := e.Subject
			if subj == "" {
				subj = e.UserID
			}
			b.AddAPIKey(b.revealer.FromBytes([]byte(e.Key)), Principal{
				TenantID:    ids.TenantID(e.TenantID),
				UserID:      ids.UserID(e.UserID),
				Subject:     subj,
				Roles:       e.Roles,
				Groups:      e.Groups,
				DisplayMeta: e.DisplayMeta,
				Attrs:       e.Attrs,
				AuthSource:  "builtin-apikey",
			})
		}
		return nil
	}

	// Line format: <key>=<tenant>:<user>:<role1,role2>
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		meta := strings.Split(parts[1], ":")
		if len(meta) < 2 {
			continue
		}
		roles := []string{RoleService}
		if len(meta) >= 3 && meta[2] != "" {
			roles = strings.Split(meta[2], ",")
		}
		b.AddAPIKey(b.revealer.FromBytes([]byte(strings.TrimSpace(parts[0]))), Principal{
			TenantID:   ids.TenantID(strings.TrimSpace(meta[0])),
			UserID:     ids.UserID(strings.TrimSpace(meta[1])),
			Subject:    strings.TrimSpace(meta[1]),
			Roles:      roles,
			AuthSource: "builtin-apikey",
		})
	}
	return nil
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	Kid string `json:"kid,omitempty"`
}

type builtinClaims struct {
	TenantID       string          `json:"tenant_id"`
	UserID         string          `json:"user_id"`
	Sub            string          `json:"sub"`
	JTI            string          `json:"jti,omitempty"`
	Roles          []string        `json:"roles,omitempty"`
	Groups         []string        `json:"groups,omitempty"`
	DisplayMeta    map[string]any  `json:"display_meta,omitempty"`
	Attrs          map[string]any  `json:"attrs,omitempty"`
	EmbeddedGrants []EmbeddedGrant `json:"peer_grants,omitempty"`
	Iat            int64           `json:"iat"`
	Exp            int64           `json:"exp"`
}

// Issue mints a signed Ed25519 JWT for the given Principal.
func (b *BuiltinProvider) Issue(_ context.Context, p Principal, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		ttl = time.Hour
	}
	now := b.clk.Now().UTC()
	exp := now.Add(ttl)

	hdrBytes, err := json.Marshal(jwtHeader{Alg: "EdDSA", Typ: "JWT"})
	if err != nil {
		return "", err
	}
	subj := p.Subject
	if subj == "" {
		subj = string(p.UserID)
	}
	claimsBytes, err := json.Marshal(builtinClaims{
		TenantID:       string(p.TenantID),
		UserID:         string(p.UserID),
		Sub:            subj,
		JTI:            p.TokenID,
		Roles:          p.Roles,
		Groups:         p.Groups,
		DisplayMeta:    p.DisplayMeta,
		Attrs:          p.Attrs,
		EmbeddedGrants: p.EmbeddedGrants,
		Iat:            now.Unix(),
		Exp:            exp.Unix(),
	})
	if err != nil {
		return "", err
	}

	signingInput := base64.RawURLEncoding.EncodeToString(hdrBytes) + "." + base64.RawURLEncoding.EncodeToString(claimsBytes)
	sig := ed25519.Sign(b.privKey, []byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// IssueHMAC mints an HS256 JWT using the configured HMAC secret.
func (b *BuiltinProvider) IssueHMAC(_ context.Context, p Principal, ttl time.Duration) (string, error) {
	if b.hmacSecret.IsZero() {
		return "", errors.New("auth: hmac secret not configured")
	}
	if ttl <= 0 {
		ttl = time.Hour
	}
	now := b.clk.Now().UTC()
	hdrBytes, err := json.Marshal(jwtHeader{Alg: "HS256", Typ: "JWT"})
	if err != nil {
		return "", err
	}
	subj := p.Subject
	if subj == "" {
		subj = string(p.UserID)
	}
	claimsBytes, err := json.Marshal(builtinClaims{
		TenantID:       string(p.TenantID),
		UserID:         string(p.UserID),
		Sub:            subj,
		JTI:            p.TokenID,
		Roles:          p.Roles,
		Groups:         p.Groups,
		DisplayMeta:    p.DisplayMeta,
		Attrs:          p.Attrs,
		EmbeddedGrants: p.EmbeddedGrants,
		Iat:            now.Unix(),
		Exp:            now.Add(ttl).Unix(),
	})
	if err != nil {
		return "", err
	}
	signingInput := base64.RawURLEncoding.EncodeToString(hdrBytes) + "." + base64.RawURLEncoding.EncodeToString(claimsBytes)
	keyBytes := b.revealer.Reveal(b.hmacSecret)
	defer secret.Zeroize(keyBytes)
	mac := hmac.New(sha256.New, keyBytes)
	mac.Write([]byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// Authenticate verifies either a registered API key (constant-time) or a builtin JWT.
func (b *BuiltinProvider) Authenticate(_ context.Context, r *http.Request) (Principal, error) {
	token := ExtractToken(r)
	if token == "" {
		return Principal{}, ErrUnauthenticated
	}

	// 1. Check API keys in constant time without early exit on first mismatch.
	b.mu.RLock()
	var matched *Principal
	rawTok := []byte(token)
	for i := range b.apiKeys {
		if b.apiKeys[i].Key.EqualBytes(rawTok) {
			cp := b.apiKeys[i].Principal
			if cp.AuthSource == "" {
				cp.AuthSource = "builtin-apikey"
			}
			matched = &cp
		}
	}
	b.mu.RUnlock()
	if matched != nil {
		return *matched, nil
	}

	// 2. Verify builtin JWT (EdDSA or HS256).
	return b.verifyJWT(token)
}

func (b *BuiltinProvider) verifyJWT(token string) (Principal, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Principal{}, ErrUnauthenticated
	}
	hdrRaw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Principal{}, ErrUnauthenticated
	}
	var hdr jwtHeader
	if err := json.Unmarshal(hdrRaw, &hdr); err != nil {
		return Principal{}, ErrUnauthenticated
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Principal{}, ErrUnauthenticated
	}
	signingInput := []byte(parts[0] + "." + parts[1])

	switch hdr.Alg {
	case "EdDSA":
		if !ed25519.Verify(b.pubKey, signingInput, sig) {
			return Principal{}, ErrUnauthenticated
		}
	case "HS256":
		if b.hmacSecret.IsZero() {
			return Principal{}, ErrUnauthenticated
		}
		keyBytes := b.revealer.Reveal(b.hmacSecret)
		mac := hmac.New(sha256.New, keyBytes)
		mac.Write(signingInput)
		expected := mac.Sum(nil)
		secret.Zeroize(keyBytes)
		if !hmac.Equal(expected, sig) {
			return Principal{}, ErrUnauthenticated
		}
	default:
		return Principal{}, ErrUnauthenticated
	}

	claimsRaw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Principal{}, ErrUnauthenticated
	}
	var claims builtinClaims
	if err := json.Unmarshal(claimsRaw, &claims); err != nil {
		return Principal{}, ErrUnauthenticated
	}
	now := b.clk.Now().UTC()
	if claims.Exp > 0 && now.Unix() >= claims.Exp {
		return Principal{}, ErrUnauthenticated
	}
	if claims.TenantID == "" || claims.UserID == "" {
		return Principal{}, ErrUnauthenticated
	}
	var iatTime, expTime time.Time
	if claims.Iat > 0 {
		iatTime = time.Unix(claims.Iat, 0).UTC()
	}
	if claims.Exp > 0 {
		expTime = time.Unix(claims.Exp, 0).UTC()
	}
	return Principal{
		TenantID:       ids.TenantID(claims.TenantID),
		UserID:         ids.UserID(claims.UserID),
		Subject:        claims.Sub,
		Roles:          claims.Roles,
		Groups:         claims.Groups,
		DisplayMeta:    claims.DisplayMeta,
		Attrs:          claims.Attrs,
		AuthSource:     "builtin-jwt",
		TokenID:        claims.JTI,
		IssuedAt:       iatTime,
		ExpiresAt:      expTime,
		EmbeddedGrants: claims.EmbeddedGrants,
	}, nil
}

const pairingAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// StartPairing generates a short-lived one-time pairing code (e.g. "AB3D-9K2M")
// for the open-source `--pair` device enrollment flow.
func (b *BuiltinProvider) StartPairing(_ context.Context, owner ids.Owner, ttl time.Duration) (PairingCode, error) {
	if err := ids.ValidateOwner(owner); err != nil {
		return PairingCode{}, err
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return PairingCode{}, fmt.Errorf("auth: pairing entropy: %w", err)
	}
	var sb strings.Builder
	for i, v := range buf {
		if i == 4 {
			sb.WriteByte('-')
		}
		sb.WriteByte(pairingAlphabet[int(v)%len(pairingAlphabet)])
	}
	code := sb.String()
	pc := PairingCode{
		Code:      code,
		Owner:     owner,
		Roles:     []string{RoleNode, RoleUser},
		ExpiresAt: b.clk.Now().UTC().Add(ttl),
	}

	b.mu.Lock()
	b.prunePairingsLocked(b.clk.Now().UTC())
	b.pairings[code] = pc
	b.mu.Unlock()
	return pc, nil
}

// ExchangePairingCode atomically consumes a pairing code and mints a node JWT.
func (b *BuiltinProvider) ExchangePairingCode(ctx context.Context, code string, nodeSubject string, tokenTTL time.Duration) (string, Principal, error) {
	normalized := strings.ToUpper(strings.TrimSpace(code))
	now := b.clk.Now().UTC()

	b.mu.Lock()
	pc, ok := b.pairings[normalized]
	if ok {
		delete(b.pairings, normalized)
	}
	b.mu.Unlock()

	if !ok || !now.Before(pc.ExpiresAt) {
		return "", Principal{}, ErrInvalidPairingCode
	}
	if tokenTTL <= 0 {
		tokenTTL = 24 * time.Hour
	}
	subj := strings.TrimSpace(nodeSubject)
	if subj == "" {
		subj = string(pc.Owner.UserID)
	}
	principal := Principal{
		TenantID:  pc.Owner.TenantID,
		UserID:    pc.Owner.UserID,
		Subject:   subj,
		Roles:     pc.Roles,
		ExpiresAt: now.Add(tokenTTL),
	}
	token, err := b.Issue(ctx, principal, tokenTTL)
	if err != nil {
		return "", Principal{}, err
	}
	return token, principal, nil
}

func (b *BuiltinProvider) prunePairingsLocked(now time.Time) {
	for k, v := range b.pairings {
		if !now.Before(v.ExpiresAt) {
			delete(b.pairings, k)
		}
	}
}
