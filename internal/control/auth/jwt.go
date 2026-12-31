package auth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

// JWKSConfig configures JWKSProvider (for both jwt-jwks and oidc kinds).
type JWKSConfig struct {
	Kind          Kind
	JWKSURL       string
	OIDCIssuer    string
	TenantClaim   string
	UserClaim     string
	DefaultTenant string // optional explicit fallback; empty enforces strict multi-tenant claim requirement
	CacheTTL      time.Duration
	HTTPClient    *http.Client
	Clock         clock.Clock
}

// JWKSProvider verifies upstream-issued JWTs (RS256, ES256, EdDSA) against a JWKS endpoint.
type JWKSProvider struct {
	cfg        JWKSConfig
	httpClient *http.Client
	clk        clock.Clock

	mu        sync.RWMutex
	jwksURL   string
	keys      map[string]crypto.PublicKey
	fetchedAt time.Time
}

// NewJWKSProvider creates a standards-compliant jwt-jwks / oidc AuthProvider.
func NewJWKSProvider(cfg JWKSConfig) *JWKSProvider {
	if cfg.Kind == "" {
		cfg.Kind = KindJWTJWKS
	}
	if cfg.TenantClaim == "" {
		cfg.TenantClaim = "tenant_id"
	}
	if cfg.UserClaim == "" {
		cfg.UserClaim = "user_id"
	}
	if cfg.CacheTTL <= 0 {
		cfg.CacheTTL = 5 * time.Minute
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	clk := cfg.Clock
	if clk == nil {
		clk = clock.Real()
	}
	return &JWKSProvider{
		cfg:        cfg,
		httpClient: hc,
		clk:        clk,
		jwksURL:    cfg.JWKSURL,
		keys:       make(map[string]crypto.PublicKey),
	}
}

// Name implements Provider.
func (p *JWKSProvider) Name() string { return string(p.cfg.Kind) }

// Authenticate verifies the bearer JWT using cached JWKS keys.
func (p *JWKSProvider) Authenticate(ctx context.Context, r *http.Request) (Principal, error) {
	token := ExtractToken(r)
	if token == "" {
		return Principal{}, ErrUnauthenticated
	}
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

	pubKey, err := p.resolveKey(ctx, hdr.Kid)
	if err != nil {
		return Principal{}, ErrUnauthenticated
	}

	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Principal{}, ErrUnauthenticated
	}
	signingInput := []byte(parts[0] + "." + parts[1])
	if !verifyJWTSignature(hdr.Alg, pubKey, signingInput, sig) {
		return Principal{}, ErrUnauthenticated
	}

	claimsRaw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Principal{}, ErrUnauthenticated
	}
	var claims map[string]any
	if err := json.Unmarshal(claimsRaw, &claims); err != nil {
		return Principal{}, ErrUnauthenticated
	}

	now := p.clk.Now().UTC()
	var iatTime, expTime time.Time
	if iatVal, ok := claims["iat"].(float64); ok && iatVal > 0 {
		iatTime = time.Unix(int64(iatVal), 0).UTC()
	}
	if expVal, ok := claims["exp"].(float64); ok && expVal > 0 {
		expTime = time.Unix(int64(expVal), 0).UTC()
		if !now.Before(expTime) {
			return Principal{}, ErrUnauthenticated
		}
	}

	tenant := claimString(claims, p.cfg.TenantClaim, "tenant_id", "tenantId", "tid")
	user := claimString(claims, p.cfg.UserClaim, "user_id", "userId", "sub")
	sub := claimString(claims, "sub", p.cfg.UserClaim)
	if tenant == "" {
		tenant = strings.TrimSpace(p.cfg.DefaultTenant)
	}
	if tenant == "" || user == "" {
		return Principal{}, ErrUnauthenticated
	}

	return Principal{
		TenantID:       ids.TenantID(tenant),
		UserID:         ids.UserID(user),
		Subject:        sub,
		Roles:          claimRoles(claims),
		Groups:         claimStringSlice(claims, "groups", "group_ids"),
		DisplayMeta:    claimMap(claims, "display_meta", "displayMeta"),
		Attrs:          claimMap(claims, "attrs", "attributes"),
		AuthSource:     string(p.cfg.Kind),
		TokenID:        claimString(claims, "jti"),
		IssuedAt:       iatTime,
		ExpiresAt:      expTime,
		EmbeddedGrants: claimEmbeddedGrants(claims, "peer_grants", "peerGrants"),
	}, nil
}

func (p *JWKSProvider) resolveKey(ctx context.Context, kid string) (crypto.PublicKey, error) {
	now := p.clk.Now()
	p.mu.RLock()
	fresh := !p.fetchedAt.IsZero() && now.Sub(p.fetchedAt) < p.cfg.CacheTTL
	key, ok := p.findKeyLocked(kid)
	p.mu.RUnlock()
	if fresh && ok {
		return key, nil
	}

	if err := p.refresh(ctx); err != nil {
		return nil, err
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	key, ok = p.findKeyLocked(kid)
	if !ok {
		return nil, errors.New("auth: key not found in jwks")
	}
	return key, nil
}

func (p *JWKSProvider) findKeyLocked(kid string) (crypto.PublicKey, bool) {
	if kid != "" {
		k, ok := p.keys[kid]
		return k, ok
	}
	for _, k := range p.keys {
		return k, true
	}
	return nil, false
}

func (p *JWKSProvider) refresh(ctx context.Context) error {
	jwksURL := p.jwksURL
	if jwksURL == "" && p.cfg.OIDCIssuer != "" {
		discURL := strings.TrimRight(p.cfg.OIDCIssuer, "/") + "/.well-known/openid-configuration"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, discURL, nil)
		if err != nil {
			return err
		}
		resp, err := p.httpClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		var disc struct {
			JWKSURI string `json:"jwks_uri"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&disc); err != nil {
			return err
		}
		if disc.JWKSURI == "" {
			return errors.New("auth: oidc discovery missing jwks_uri")
		}
		jwksURL = disc.JWKSURI
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return err
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("auth: jwks status %d", resp.StatusCode)
	}

	var doc struct {
		Keys []jwkKey `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&doc); err != nil {
		return err
	}
	parsed := make(map[string]crypto.PublicKey, len(doc.Keys))
	for i, k := range doc.Keys {
		pub, err := k.toPublicKey()
		if err != nil {
			continue
		}
		id := k.Kid
		if id == "" {
			id = fmt.Sprintf("key-%d", i)
		}
		parsed[id] = pub
	}
	p.mu.Lock()
	p.jwksURL = jwksURL
	p.keys = parsed
	p.fetchedAt = p.clk.Now()
	p.mu.Unlock()
	return nil
}

type jwkKey struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Crv string `json:"crv"`
	N   string `json:"n"`
	E   string `json:"e"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func (k jwkKey) toPublicKey() (crypto.PublicKey, error) {
	switch k.Kty {
	case "OKP":
		if k.Crv != "Ed25519" {
			return nil, errors.New("unsupported OKP curve")
		}
		raw, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return nil, errors.New("invalid ed25519 key")
		}
		return ed25519.PublicKey(raw), nil
	case "RSA":
		nb, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil {
			return nil, err
		}
		eb, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil {
			return nil, err
		}
		e := 0
		for _, b := range eb {
			e = (e << 8) | int(b)
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: e}, nil
	case "EC":
		if k.Crv != "P-256" {
			return nil, errors.New("unsupported EC curve")
		}
		xb, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil {
			return nil, err
		}
		yb, err := base64.RawURLEncoding.DecodeString(k.Y)
		if err != nil {
			return nil, err
		}
		return &ecdsa.PublicKey{
			Curve: elliptic.P256(),
			X:     new(big.Int).SetBytes(xb),
			Y:     new(big.Int).SetBytes(yb),
		}, nil
	default:
		return nil, fmt.Errorf("unsupported kty %q", k.Kty)
	}
}

func verifyJWTSignature(alg string, pub crypto.PublicKey, signingInput, sig []byte) bool {
	switch alg {
	case "EdDSA":
		edPub, ok := pub.(ed25519.PublicKey)
		return ok && ed25519.Verify(edPub, signingInput, sig)
	case "RS256":
		rsaPub, ok := pub.(*rsa.PublicKey)
		if !ok {
			return false
		}
		h := sha256.Sum256(signingInput)
		return rsa.VerifyPKCS1v15(rsaPub, crypto.SHA256, h[:], sig) == nil
	case "ES256":
		ecPub, ok := pub.(*ecdsa.PublicKey)
		if !ok || len(sig) != 64 {
			return false
		}
		h := sha256.Sum256(signingInput)
		r := new(big.Int).SetBytes(sig[:32])
		s := new(big.Int).SetBytes(sig[32:])
		return ecdsa.Verify(ecPub, h[:], r, s)
	default:
		return false
	}
}

func claimString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if k == "" {
			continue
		}
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func claimRoles(m map[string]any) []string {
	raw, ok := m["roles"]
	if !ok {
		return []string{RoleUser}
	}
	arr, ok := raw.([]any)
	if !ok {
		return []string{RoleUser}
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return []string{RoleUser}
	}
	return out
}

func claimStringSlice(m map[string]any, keys ...string) []string {
	for _, k := range keys {
		raw, ok := m[k]
		if !ok {
			continue
		}
		arr, ok := raw.([]any)
		if !ok {
			continue
		}
		out := make([]string, 0, len(arr))
		seen := make(map[string]struct{}, len(arr))
		for _, item := range arr {
			if s, ok := item.(string); ok {
				s = strings.TrimSpace(s)
				if s != "" {
					if _, dup := seen[s]; !dup {
						seen[s] = struct{}{}
						out = append(out, s)
					}
				}
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

func claimMap(m map[string]any, keys ...string) map[string]any {
	for _, k := range keys {
		if raw, ok := m[k]; ok {
			if sub, ok := raw.(map[string]any); ok && len(sub) > 0 {
				cp := make(map[string]any, len(sub))
				for sk, sv := range sub {
					cp[sk] = sv
				}
				return cp
			}
		}
	}
	return nil
}

func claimEmbeddedGrants(m map[string]any, keys ...string) []EmbeddedGrant {
	for _, k := range keys {
		raw, ok := m[k]
		if !ok {
			continue
		}
		buf, err := json.Marshal(raw)
		if err != nil {
			continue
		}
		var out []EmbeddedGrant
		if err := json.Unmarshal(buf, &out); err == nil && len(out) > 0 {
			return out
		}
	}
	return nil
}
