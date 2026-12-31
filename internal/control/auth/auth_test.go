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
