package signal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

// ErrRejected is returned when an Interceptor refuses an envelope or access is denied.
var ErrRejected = errors.New("signal: rejected")

// AccessChecker allows DefaultRouter to validate cross-user grants without
// importing internal/control/grant (preserves R4 layering).
type AccessChecker interface {
	CanSignal(ctx context.Context, caller ids.Owner, target ids.NodeKey) (bool, error)
	// ResolveSharedTarget resolves a target NodeID shared with caller to its full NodeKey.
	ResolveSharedTarget(ctx context.Context, caller ids.Owner, targetNodeID ids.NodeID) (ids.NodeKey, bool, error)
}

// RouterOption customizes DefaultRouter.
type RouterOption func(*DefaultRouter)

// WithClock injects a clock.Clock.
func WithClock(clk clock.Clock) RouterOption {
	return func(r *DefaultRouter) {
		if clk != nil {
			r.clk = clk
		}
	}
}

// WithAccessChecker installs a cross-user grant authorization checker.
func WithAccessChecker(ac AccessChecker) RouterOption {
	return func(r *DefaultRouter) {
		r.access = ac
	}
}

// DefaultRouter implements Router.
type DefaultRouter struct {
	registry mesh.Registry
	hub      Hub
	clk      clock.Clock
	access   AccessChecker

	mu          sync.RWMutex
	interceptor Interceptor
}

// NewRouter constructs a DefaultRouter.
func NewRouter(reg mesh.Registry, hub Hub, opts ...RouterOption) *DefaultRouter {
	r := &DefaultRouter{
		registry: reg,
		hub:      hub,
		clk:      clock.Real(),
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// SetInterceptor installs an Interceptor (e.g. wake.Coordinator).
func (r *DefaultRouter) SetInterceptor(i Interceptor) {
	r.mu.Lock()
	r.interceptor = i
	r.mu.Unlock()
}

// Send validates sender scope and cross-user grants, consults the Interceptor
// (for Click-to-Wake), and publishes the envelope to the target node channel.
func (r *DefaultRouter) Send(ctx context.Context, p auth.Principal, env Envelope) (SendResult, error) {
	callerOwner := p.Owner()
	if env.From.Owner == (ids.Owner{}) {
		env.From.Owner = callerOwner
	}
	if env.From.Owner != callerOwner && !p.HasRole(auth.RoleAdmin) && !p.HasRole(auth.RoleService) {
		return SendResult{}, auth.ErrForbidden
	}

	// Resolve target node: try caller's own namespace first, then shared grants if configured.
	if env.To.Owner == (ids.Owner{}) {
		env.To.Owner = callerOwner
	}
	target, err := r.registry.Get(ctx, env.To)
	if errors.Is(err, mesh.ErrNotFound) && r.access != nil && env.To.Owner == callerOwner {
		if sharedKey, ok, rerr := r.access.ResolveSharedTarget(ctx, callerOwner, env.To.NodeID); rerr == nil && ok {
			env.To = sharedKey
			target, err = r.registry.Get(ctx, sharedKey)
		}
	}
	if err != nil {
		return SendResult{}, err
	}

	// Authorization: owner, service/admin, or active cross-user grant.
	isOwner := target.Key.Owner == callerOwner
	isPrivileged := p.HasRole(auth.RoleAdmin) || p.HasRole(auth.RoleService)
	if !isOwner && !isPrivileged {
		if r.access == nil {
			return SendResult{}, auth.ErrForbidden
		}
		allowed, err := r.access.CanSignal(ctx, callerOwner, target.Key)
		if err != nil {
			return SendResult{}, err
		}
		if !allowed {
			return SendResult{}, auth.ErrForbidden
		}
	}

	// Respect allowRemoteAccess flag when signaling across users or when disabled on target.
	if !target.AllowRemoteAccess && !isPrivileged && !isOwner {
		return SendResult{}, auth.ErrForbidden
	}

	// Enforce boot generation when explicitly requested on an already-online target.
	if env.TargetBootID != "" && target.Presence == mesh.PresenceOnline && target.BootID != "" && target.BootID != env.TargetBootID {
		return SendResult{}, mesh.ErrStaleBoot
	}

	if env.ID == "" {
		buf := make([]byte, 8)
		_, _ = rand.Read(buf)
		env.ID = "sig_" + hex.EncodeToString(buf)
	}
	if env.CreatedAt.IsZero() {
		env.CreatedAt = r.clk.Now().UTC()
	}

	r.mu.RLock()
	ic := r.interceptor
	r.mu.RUnlock()

	if ic != nil {
		verdict, err := ic.Intercept(ctx, env, target)
		if err != nil {
			return SendResult{}, err
		}
		switch verdict.Decision {
		case DecisionHold:
			return SendResult{
				Delivered:  false,
				Waking:     true,
				RetryAfter: verdict.RetryAfter,
			}, nil
		case DecisionReject:
			return SendResult{}, fmt.Errorf("%w: %s", ErrRejected, verdict.Reason)
		case DecisionDeliver:
		}
	}

	if err := r.hub.Publish(ctx, target.Key, env); err != nil {
		return SendResult{}, err
	}
	return SendResult{Delivered: true}, nil
}

// Deliver publishes env directly to the Hub, bypassing interception (used by wake).
func (r *DefaultRouter) Deliver(ctx context.Context, env Envelope) error {
	if env.ID == "" {
		buf := make([]byte, 8)
		_, _ = rand.Read(buf)
		env.ID = "sig_" + hex.EncodeToString(buf)
	}
	if env.CreatedAt.IsZero() {
		env.CreatedAt = r.clk.Now().UTC()
	}
	return r.hub.Publish(ctx, env.To, env)
}
