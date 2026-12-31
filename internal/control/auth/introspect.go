package auth

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

// IntrospectConfig configures IntrospectProvider.
type IntrospectConfig struct {
	Endpoint    string // upstream /userinfo or token introspection URL
	CacheTTL    time.Duration
	TenantClaim string
	UserClaim   string
	HTTPClient  *http.Client
	Clock       clock.Clock
}

type cachedPrincipal struct {
	principal Principal
	expiresAt time.Time
}

// IntrospectProvider delegates token validation to an upstream HTTP user-info
// endpoint and caches positive lookups keyed by SHA-256(token) for CacheTTL (default 60s).
type IntrospectProvider struct {
	cfg        IntrospectConfig
	httpClient *http.Client
	clk        clock.Clock

	mu    sync.RWMutex
	cache map[[32]byte]cachedPrincipal
}

// NewIntrospectProvider builds an IntrospectProvider.
func NewIntrospectProvider(cfg IntrospectConfig) *IntrospectProvider {
	if cfg.CacheTTL <= 0 {
		cfg.CacheTTL = 60 * time.Second
	}
	if cfg.TenantClaim == "" {
		cfg.TenantClaim = "tenant_id"
	}
	if cfg.UserClaim == "" {
		cfg.UserClaim = "user_id"
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Second}
	}
	clk := cfg.Clock
	if clk == nil {
		clk = clock.Real()
	}
	return &IntrospectProvider{
		cfg:        cfg,
		httpClient: hc,
		clk:        clk,
		cache:      make(map[[32]byte]cachedPrincipal),
	}
}

// Name implements Provider.
func (p *IntrospectProvider) Name() string { return string(KindIntrospect) }

// Authenticate validates the request token against the upstream endpoint with SHA-256 hash caching.
func (p *IntrospectProvider) Authenticate(ctx context.Context, r *http.Request) (Principal, error) {
	token := ExtractToken(r)
	if token == "" {
		return Principal{}, ErrUnauthenticated
	}

	hash := sha256.Sum256([]byte(token))
	now := p.clk.Now().UTC()

	p.mu.RLock()
	if entry, ok := p.cache[hash]; ok && now.Before(entry.expiresAt) {
		p.mu.RUnlock()
		return entry.principal, nil
	}
	p.mu.RUnlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.cfg.Endpoint, nil)
	if err != nil {
		return Principal{}, ErrUnauthenticated
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return Principal{}, ErrUnauthenticated
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Principal{}, ErrUnauthenticated
	}

	var payload map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return Principal{}, ErrUnauthenticated
	}

	tenant := claimString(payload, p.cfg.TenantClaim, "tenant_id", "tenantId", "tid")
	user := claimString(payload, p.cfg.UserClaim, "user_id", "userId", "id", "sub")
	sub := claimString(payload, "sub", p.cfg.UserClaim, "id")
	if tenant == "" {
		tenant = "default"
	}
	if user == "" {
		return Principal{}, ErrUnauthenticated
	}

	exp := now.Add(p.cfg.CacheTTL)
	principal := Principal{
		TenantID:  ids.TenantID(tenant),
		UserID:    ids.UserID(user),
		Subject:   sub,
		Roles:     claimRoles(payload),
		ExpiresAt: exp,
	}

	p.mu.Lock()
	p.cache[hash] = cachedPrincipal{principal: principal, expiresAt: exp}
	p.mu.Unlock()
	return principal, nil
}
