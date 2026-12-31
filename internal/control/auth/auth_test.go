package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
)

func TestBuiltinAPIKeyAndJWTAndPairing(t *testing.T) {
	fakeClk := clock.NewFake(time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC))
	rev := secret.NewRevealer()
	prov, err := NewBuiltinProvider(
		WithClock(fakeClk),
		WithHMACSecret(rev.FromBytes([]byte("test-hmac-secret-32-bytes-minimum"))),
	)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Constant-time API key auth.
	prov.AddAPIKey(rev.FromBytes([]byte("svc-secret-key")), Principal{
		TenantID: "t1",
		UserID:   "svc-control",
		Subject:  "svc-control",
		Roles:    []string{RoleService},
	})
	req := httptest.NewRequest(http.MethodGet, "/v1/intents", nil)
	req.Header.Set("Authorization", "Bearer svc-secret-key")
	p, err := prov.Authenticate(context.Background(), req)
	if err != nil || p.TenantID != "t1" || !p.HasRole(RoleService) {
		t.Fatalf("API key auth failed: p=%+v err=%v", p, err)
	}

	// 2. Ed25519 JWT issue, authenticate, and expire.
	tok, err := prov.Issue(context.Background(), Principal{
		TenantID: "t1",
		UserID:   "u42",
		Roles:    []string{RoleUser},
	}, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	req2 := httptest.NewRequest(http.MethodGet, "/v1/nodes", nil)
	req2.Header.Set("Authorization", "Bearer "+tok)
	p2, err := prov.Authenticate(context.Background(), req2)
	if err != nil || p2.UserID != "u42" {
		t.Fatalf("Ed25519 JWT auth failed: p=%+v err=%v", p2, err)
	}

	// 3. HS256 JWT support.
	hsTok, err := prov.IssueHMAC(context.Background(), Principal{
		TenantID: "t2",
		UserID:   "u99",
		Roles:    []string{RoleNode},
	}, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	reqHS := httptest.NewRequest(http.MethodGet, "/v1/nodes", nil)
	reqHS.Header.Set("Authorization", "Bearer "+hsTok)
	if pHS, err := prov.Authenticate(context.Background(), reqHS); err != nil || pHS.TenantID != "t2" {
		t.Fatalf("HS256 auth failed: p=%+v err=%v", pHS, err)
	}

	// 4. Pairing code flow (--pair).
	pc, err := prov.StartPairing(context.Background(), ids.Owner{TenantID: "t1", UserID: "u42"}, 2*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	nodeTok, nodePrinc, err := prov.ExchangePairingCode(context.Background(), pc.Code, "node-byo-1", time.Hour)
	if err != nil {
		t.Fatalf("ExchangePairingCode: %v", err)
	}
	if nodePrinc.Subject != "node-byo-1" || !nodePrinc.HasRole(RoleNode) {
		t.Fatalf("unexpected node principal: %+v", nodePrinc)
	}
	// Reusing pairing code must fail.
	if _, _, err := prov.ExchangePairingCode(context.Background(), pc.Code, "node-byo-2", time.Hour); err == nil {
		t.Fatal("expected reused pairing code to fail")
	}
	reqNode := httptest.NewRequest(http.MethodPost, "/v1/mesh/devicenet/register", nil)
	reqNode.Header.Set("Authorization", "Bearer "+nodeTok)
	if _, err := prov.Authenticate(context.Background(), reqNode); err != nil {
		t.Fatalf("paired node token auth failed: %v", err)
	}

	// Advance clock past JWT expiry.
	fakeClk.Advance(11 * time.Minute)
	if _, err := prov.Authenticate(context.Background(), req2); err == nil {
		t.Fatal("expected expired JWT to fail")
	}
}

func TestIntrospectProviderCachesByTokenHash(t *testing.T) {
	fakeClk := clock.NewFake(time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC))
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer upstream-token-1" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tenant_id": "t-up",
			"user_id":   "u-up",
			"roles":     []string{"user"},
		})
	}))
	defer upstream.Close()

	prov := NewIntrospectProvider(IntrospectConfig{
		Endpoint: upstream.URL,
		CacheTTL: 60 * time.Second,
		Clock:    fakeClk,
	})

	req := httptest.NewRequest(http.MethodGet, "/v1/nodes", nil)
	req.Header.Set("Authorization", "Bearer upstream-token-1")

	for i := 0; i < 3; i++ {
		p, err := prov.Authenticate(context.Background(), req)
		if err != nil || p.TenantID != "t-up" || p.UserID != "u-up" {
			t.Fatalf("call %d failed: p=%+v err=%v", i, p, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 upstream call due to 60s cache, got %d", calls.Load())
	}

	fakeClk.Advance(61 * time.Second)
	if _, err := prov.Authenticate(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 upstream calls after cache expiry, got %d", calls.Load())
	}
}

func TestJWKSProviderEdDSA(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]string{
				{
					"kty": "OKP",
					"kid": "k1",
					"crv": "Ed25519",
					"x":   base64.RawURLEncoding.EncodeToString(pub),
				},
			},
		})
	}))
	defer jwksSrv.Close()

	hdr, _ := json.Marshal(map[string]string{"alg": "EdDSA", "typ": "JWT", "kid": "k1"})
	clm, _ := json.Marshal(map[string]any{
		"tenant_id": "t-jwks",
		"user_id":   "u-jwks",
		"exp":       time.Now().Add(time.Hour).Unix(),
	})
	input := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(clm)
	sig := ed25519.Sign(priv, []byte(input))
	jwtTok := input + "." + base64.RawURLEncoding.EncodeToString(sig)

	prov := NewJWKSProvider(JWKSConfig{JWKSURL: jwksSrv.URL})
	req := httptest.NewRequest(http.MethodGet, "/v1/nodes", nil)
	req.Header.Set("Authorization", "Bearer "+jwtTok)
	p, err := prov.Authenticate(context.Background(), req)
	if err != nil || p.TenantID != "t-jwks" || p.UserID != "u-jwks" {
		t.Fatalf("JWKS auth failed: p=%+v err=%v", p, err)
	}
}

func TestJWKSClaimsPassthroughAndStrictTenantFallback(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]string{{
				"kty": "OKP", "kid": "k2", "crv": "Ed25519",
				"x": base64.RawURLEncoding.EncodeToString(pub),
			}},
		})
	}))
	defer jwksSrv.Close()

	signToken := func(claims map[string]any) string {
		hdr, _ := json.Marshal(map[string]string{"alg": "EdDSA", "typ": "JWT", "kid": "k2"})
		clm, _ := json.Marshal(claims)
		input := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(clm)
		sig := ed25519.Sign(priv, []byte(input))
		return input + "." + base64.RawURLEncoding.EncodeToString(sig)
	}

	// 1. Groups, display_meta, jti, and L1 zero-callback peer_grants are parsed accurately.
	richTok := signToken(map[string]any{
		"tenant_id":    "acme",
		"user_id":      "bob",
		"jti":          "jti-abc-123",
		"iat":          time.Now().Add(-time.Minute).Unix(),
		"exp":          time.Now().Add(time.Hour).Unix(),
		"groups":       []string{"team-eng", "oncall"},
		"display_meta": map[string]any{"name": "Bob Chen", "dept": "platform"},
		"peer_grants": []map[string]any{{
			"externalId": "asset-gpu-01",
			"preset":     "collaborator",
			"protocols":  []string{"dsh.v2"},
		}},
	})
	prov := NewJWKSProvider(JWKSConfig{JWKSURL: jwksSrv.URL})
	req := httptest.NewRequest(http.MethodGet, "/v1/nodes", nil)
	req.Header.Set("Authorization", "Bearer "+richTok)
	p, err := prov.Authenticate(context.Background(), req)
	if err != nil {
		t.Fatalf("rich JWKS auth failed: %v", err)
	}
	if !p.HasGroup("team-eng") || !p.HasGroup("oncall") || p.TokenID != "jti-abc-123" || p.AuthSource != string(KindJWTJWKS) {
		t.Fatalf("unexpected principal metadata: %+v", p)
	}
	if p.DisplayMeta["dept"] != "platform" || len(p.EmbeddedGrants) != 1 || p.EmbeddedGrants[0].ExternalID != "asset-gpu-01" {
		t.Fatalf("unexpected display_meta or peer_grants: %+v", p)
	}

	// 2. Missing tenant claim must Fail-Closed when DefaultTenant is unset (no silent "default").
	noTenantTok := signToken(map[string]any{
		"user_id": "bob",
		"exp":     time.Now().Add(time.Hour).Unix(),
	})
	reqNoTenant := httptest.NewRequest(http.MethodGet, "/v1/nodes", nil)
	reqNoTenant.Header.Set("Authorization", "Bearer "+noTenantTok)
	if _, err := prov.Authenticate(context.Background(), reqNoTenant); err == nil {
		t.Fatal("expected missing tenant claim to fail closed when DefaultTenant is empty")
	}

	// 3. Explicit DefaultTenant allows controlled fallback.
	provWithDefault := NewJWKSProvider(JWKSConfig{JWKSURL: jwksSrv.URL, DefaultTenant: "explicit-default"})
	pDef, err := provWithDefault.Authenticate(context.Background(), reqNoTenant)
	if err != nil || pDef.TenantID != "explicit-default" {
		t.Fatalf("expected explicit DefaultTenant fallback, got p=%+v err=%v", pDef, err)
	}
}
