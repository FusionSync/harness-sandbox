package auth

import (
	"context"
	"net/http"
	"strings"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

// Owner extracts the (TenantID, UserID) owner from a Principal.
func (p Principal) Owner() ids.Owner {
	return ids.Owner{TenantID: p.TenantID, UserID: p.UserID}
}

// HasRole reports whether p carries the named role.
func (p Principal) HasRole(role string) bool {
	for _, r := range p.Roles {
		if r == role {
			return true
		}
	}
	return false
}

// HasGroup reports whether p belongs to the named group.
func (p Principal) HasGroup(group string) bool {
	for _, g := range p.Groups {
		if g == group {
			return true
		}
	}
	return false
}

// WithPrincipal attaches p to ctx under ContextKey.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ContextKey, p)
}

// FromContext retrieves the authenticated Principal from ctx.
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ContextKey).(Principal)
	return p, ok
}

// ExtractToken pulls a credential token from Authorization Bearer, X-API-Key,
// or ?token= query parameter (used by browser WebSocket handshakes).
func ExtractToken(r *http.Request) string {
	if authz := strings.TrimSpace(r.Header.Get("Authorization")); authz != "" {
		if len(authz) > 7 && strings.EqualFold(authz[:7], "Bearer ") {
			return strings.TrimSpace(authz[7:])
		}
	}
	if key := strings.TrimSpace(r.Header.Get("X-API-Key")); key != "" {
		return key
	}
	if q := strings.TrimSpace(r.URL.Query().Get("token")); q != "" {
		return q
	}
	return ""
}

// Middleware authenticates incoming HTTP requests via p and stores the
// Principal in the request context. On failure, onError is called (or 401 is
// written if onError is nil).
func Middleware(p Provider, onError func(http.ResponseWriter, *http.Request, error)) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			principal, err := p.Authenticate(r.Context(), r)
			if err != nil {
				if onError != nil {
					onError(w, r, err)
					return
				}
				http.Error(w, `{"code":"unauthenticated","message":"authentication required"}`, http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), principal)))
		})
	}
}

// ChainProvider tries multiple providers in order until one authenticates the request.
type ChainProvider struct {
	providers []Provider
}

// NewChainProvider builds a composite Provider.
func NewChainProvider(providers ...Provider) *ChainProvider {
	return &ChainProvider{providers: providers}
}

// Name implements Provider.
func (c *ChainProvider) Name() string { return "chain" }

// Authenticate tries each configured provider in order.
func (c *ChainProvider) Authenticate(ctx context.Context, r *http.Request) (Principal, error) {
	var lastErr error = ErrUnauthenticated
	for _, p := range c.providers {
		if p == nil {
			continue
		}
		pr, err := p.Authenticate(ctx, r)
		if err == nil {
			return pr, nil
		}
		lastErr = err
	}
	return Principal{}, lastErr
}
