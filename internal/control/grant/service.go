package grant

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

// DefaultTicketTTL is the default lifetime of issued role tickets.
const DefaultTicketTTL = 5 * time.Minute

// AccessDecision captures the resolved role and scope constraints for a caller on a node.
type AccessDecision struct {
	Allowed         bool
	DecisionID      string
	Preset          Preset
	Role            Role
	Capabilities    []string
	AllowedRoots    []string
	AllowedSessions []string
	AllowTerminal   bool
	GrantID         string
	MatchedRule     string
	Source          PolicySource
	Reason          string
}

// ServiceOption customizes DefaultService.
type ServiceOption func(*DefaultService)

// WithRevocationStore attaches a shared RevocationStore (sub-2s Kill Switch).
func WithRevocationStore(rs *RevocationStore) ServiceOption {
	return func(s *DefaultService) {
		if rs != nil {
			s.revocations = rs
		}
	}
}

// WithPolicyWebhook attaches an optional L3 enterprise PolicyWebhookAuthorizer.
func WithPolicyWebhook(w Authorizer) ServiceOption {
	return func(s *DefaultService) {
		s.webhook = w
	}
}

// WithAllowImplicitServiceAccess explicitly enables implicit RoleAppLocked access
// for service/admin principals lacking a matching grant (default: false / Fail-Closed).
func WithAllowImplicitServiceAccess(allow bool) ServiceOption {
	return func(s *DefaultService) {
		s.allowImplicitServiceAccess = allow
	}
}

// DefaultService implements grant.Service plus unified 4-tier progressive authorization,
// idempotent ExternalRef bindings, and sub-2s principal revocation.
type DefaultService struct {
	repo                       Repository
	signer                     Signer
	clk                        clock.Clock
	ticketTTL                  time.Duration
	revocations                *RevocationStore
	webhook                    Authorizer
	allowImplicitServiceAccess bool

	mu    sync.RWMutex
	chain *ChainAuthorizer
}

// NewService creates a DefaultService.
func NewService(repo Repository, signer Signer, clk clock.Clock, opts ...ServiceOption) *DefaultService {
	if clk == nil {
		clk = clock.Real()
	}
	s := &DefaultService{
		repo:        repo,
		signer:      signer,
		clk:         clk,
		ticketTTL:   DefaultTicketTTL,
		revocations: NewRevocationStore(),
	}
	for _, opt := range opts {
		opt(s)
	}
	s.rebuildChain()
	return s
}

func (s *DefaultService) rebuildChain() {
	s.mu.Lock()
	s.chain = NewChainAuthorizer(ChainConfig{
		Repo:                       s.repo,
		Revocations:                s.revocations,
		Webhook:                    s.webhook,
		Clock:                      s.clk,
		AllowImplicitServiceAccess: s.allowImplicitServiceAccess,
	})
	s.mu.Unlock()
}

// SetPolicyWebhook installs or replaces the optional L3 PolicyWebhookAuthorizer at runtime.
func (s *DefaultService) SetPolicyWebhook(w Authorizer) {
	s.webhook = w
	s.rebuildChain()
}

// Revocations returns the underlying RevocationStore.
func (s *DefaultService) Revocations() *RevocationStore {
	return s.revocations
}

// RevokePrincipal activates the sub-2s Kill Switch for owner, advancing revoked_before
// monotonically so all older unexpired JWTs and local grants are immediately denied.
func (s *DefaultService) RevokePrincipal(owner ids.Owner) time.Time {
	return s.revocations.RevokePrincipal(owner, s.clk.Now().UTC())
}

// RevokeJTI adds a JWT ID to the short-TTL denylist.
func (s *DefaultService) RevokeJTI(jti string, ttl time.Duration) {
	if ttl <= 0 {
		ttl = time.Hour
	}
	s.revocations.RevokeJTI(jti, s.clk.Now().UTC().Add(ttl))
}

// IsPrincipalRevoked checks whether p has been revoked via the Kill Switch using the service clock.
func (s *DefaultService) IsPrincipalRevoked(p auth.Principal) (bool, string) {
	return s.revocations.IsRevoked(p, s.clk.Now().UTC())
}

// Authorize evaluates a full 4-tier AuthzRequest via ChainAuthorizer.
func (s *DefaultService) Authorize(ctx context.Context, req AuthzRequest) (AuthzDecision, error) {
	s.mu.RLock()
	ch := s.chain
	s.mu.RUnlock()
	return ch.Authorize(ctx, req)
}

// Simulate executes a side-effect-free authorization simulation for `/v1/policy/simulate`.
func (s *DefaultService) Simulate(ctx context.Context, req AuthzRequest) (AuthzDecision, error) {
	return s.Authorize(ctx, req)
}

// Create stores a new PolicyBinding / Grant. Supports both legacy Grant fields
// (Resource + Grantee + Role) and Stage 5 unified PolicyBinding fields (Subject,
// Selector, Preset, Capabilities, Protocols, Effect, Source, ExternalRef, Revision).
func (s *DefaultService) Create(ctx context.Context, p auth.Principal, g Grant) (Grant, error) {
	isPrivileged := p.HasRole(auth.RoleAdmin) || p.HasRole(auth.RoleService)

	// Normalize Subject / Grantee.
	if g.Subject == nil {
		if err := ids.ValidateOwner(g.Grantee); err != nil {
			return Grant{}, err
		}
		g.Subject = &SubjectRef{
			TenantID: g.Grantee.TenantID,
			Type:     SubjectUser,
			ID:       string(g.Grantee.UserID),
		}
	} else {
		if g.Subject.TenantID == "" {
			g.Subject.TenantID = p.TenantID
		}
		if g.Subject.Type == "" {
			g.Subject.Type = SubjectUser
		}
		if g.Subject.Type == SubjectUser && g.Grantee == (ids.Owner{}) {
			g.Grantee = ids.Owner{TenantID: g.Subject.TenantID, UserID: ids.UserID(g.Subject.ID)}
		}
	}

	// Normalize Resource / Selector.
	if g.Selector == nil {
		if err := ids.ValidateNodeKey(g.Resource); err != nil {
			return Grant{}, err
		}
		if p.Owner() != g.Resource.Owner && !isPrivileged {
			return Grant{}, auth.ErrForbidden
		}
	} else {
		if g.Selector.NodeKey.NodeID != "" && g.Selector.NodeKey.Owner != (ids.Owner{}) {
			if err := ids.ValidateNodeKey(g.Selector.NodeKey); err != nil {
				return Grant{}, err
			}
			if g.Resource == (ids.NodeKey{}) {
				g.Resource = g.Selector.NodeKey
			}
			if p.Owner() != g.Selector.NodeKey.Owner && !isPrivileged {
				return Grant{}, auth.ErrForbidden
			}
		} else if len(g.Selector.Labels) > 0 || g.Selector.ExternalID != "" {
			// Label or externalId-based tenant-wide selectors require admin/service unless scoped to owner.
			if !isPrivileged && g.Resource.Owner != p.Owner() {
				g.Resource.Owner = p.Owner()
			}
		} else {
			return Grant{}, fmt.Errorf("grant: selector must specify nodeKey, externalId, or labels")
		}
	}

	if g.Effect == "" {
		g.Effect = EffectAllow
	}
	if g.Effect != EffectAllow && g.Effect != EffectDeny {
		return Grant{}, fmt.Errorf("grant: unsupported effect %q", g.Effect)
	}
	if g.Source == "" {
		g.Source = SourceLocal
	}
	if g.Source != SourceLocal && g.Source != SourcePush && g.Source != SourceJWT {
		return Grant{}, fmt.Errorf("grant: unsupported source %q", g.Source)
	}

	// Resolve Preset & Role with monotonic non-amplification.
	if g.Preset != "" {
		if _, ok := LookupPreset(g.Preset); !ok {
			return Grant{}, fmt.Errorf("grant: unsupported preset %q", g.Preset)
		}
	}
	if g.Role != "" {
		switch g.Role {
		case RoleOwner, RoleAppLocked, RoleGuest:
		default:
			return Grant{}, fmt.Errorf("grant: unsupported role %q", g.Role)
		}
	}
	if g.Role == "" && g.Preset == "" {
		g.Role = RoleGuest
	}
	if g.Effect == EffectAllow {
		preset, role, caps, _ := ResolveEffectivePolicy(g.Preset, g.Role, g.Capabilities, g.Scopes, nil)
		g.Preset = preset
		g.Role = role
		g.Capabilities = caps
	} else if g.Role == "" {
		g.Role = RoleGuest
	}

	// Idempotent Upsert by ExternalRef (L2 Push).
	if g.ExternalRef != "" {
		if br, ok := s.repo.(BindingRepository); ok {
			tenant := p.TenantID
			if existing, err := br.GetByExternalRef(ctx, tenant, g.ExternalRef); err == nil {
				if g.Revision > 0 && existing.Revision > g.Revision {
					return Grant{}, fmt.Errorf("%w: incoming %d < existing %d", ErrStaleRevision, g.Revision, existing.Revision)
				}
				g.ID = existing.ID
				g.CreatedAt = existing.CreatedAt
			}
		}
	}

	now := s.clk.Now().UTC()
	if g.ID == "" {
		buf := make([]byte, 12)
		_, _ = rand.Read(buf)
		g.ID = "grt_" + hex.EncodeToString(buf)
	}
	if g.CreatedBy == (ids.Owner{}) {
		g.CreatedBy = p.Owner()
	}
	if g.CreatedAt.IsZero() {
		g.CreatedAt = now
	}
	if g.ExpiresAt.IsZero() {
		g.ExpiresAt = now.Add(24 * time.Hour)
	}
	if err := s.repo.Put(ctx, g); err != nil {
		return Grant{}, err
	}
	return g, nil
}

// DeleteByExternalRef idempotently removes a binding pushed with externalRef (L2 Push).
func (s *DefaultService) DeleteByExternalRef(ctx context.Context, p auth.Principal, externalRef string) error {
	if !p.HasRole(auth.RoleAdmin) && !p.HasRole(auth.RoleService) {
		return auth.ErrForbidden
	}
	br, ok := s.repo.(BindingRepository)
	if !ok {
		return ErrNotFound
	}
	return br.DeleteByExternalRef(ctx, p.TenantID, externalRef)
}

// RevokeByResource removes all grants targeting nodeKey (cascading cleanup on node delete / sandbox revoke).
func (s *DefaultService) RevokeByResource(ctx context.Context, res ids.NodeKey) (int, error) {
	if br, ok := s.repo.(BindingRepository); ok {
		return br.DeleteByResource(ctx, res)
	}
	list, err := s.repo.ListByResource(ctx, res)
	if err != nil {
		return 0, err
	}
	for _, g := range list {
		_ = s.repo.Delete(ctx, g.ID)
	}
	return len(list), nil
}

// Revoke removes a grant immediately after verifying ownership.
func (s *DefaultService) Revoke(ctx context.Context, p auth.Principal, id string) error {
	if id == "" {
		return ErrNotFound
	}
	if !p.HasRole(auth.RoleAdmin) && !p.HasRole(auth.RoleService) {
		owned, err := s.List(ctx, p)
		if err != nil {
			return err
		}
		found := false
		for _, g := range owned {
			if g.ID == id {
				if g.Resource.Owner != p.Owner() && g.CreatedBy != p.Owner() {
					return auth.ErrForbidden
				}
				found = true
				break
			}
		}
		if !found {
			return ErrNotFound
		}
	}
	return s.repo.Delete(ctx, id)
}

// List returns active grants visible to p (admin/service sees all tenant bindings;
// regular users see bindings granted to them/their groups and bindings they created).
func (s *DefaultService) List(ctx context.Context, p auth.Principal) ([]Grant, error) {
	now := s.clk.Now().UTC()
	if br, ok := s.repo.(BindingRepository); ok {
		all, err := br.ListAll(ctx)
		if err != nil {
			return nil, err
		}
		isPrivileged := p.HasRole(auth.RoleAdmin) || p.HasRole(auth.RoleService)
		out := make([]Grant, 0, len(all))
		for _, g := range all {
			if !g.ExpiresAt.IsZero() && !now.Before(g.ExpiresAt) {
				continue
			}
			if isPrivileged {
				if g.Resource.Owner.TenantID == p.TenantID || g.CreatedBy.TenantID == p.TenantID ||
					(g.Subject != nil && g.Subject.TenantID == p.TenantID) || g.Grantee.TenantID == p.TenantID {
					out = append(out, g)
				}
				continue
			}
			if bindingMatchesPrincipal(g, p) || g.Resource.Owner == p.Owner() || g.CreatedBy == p.Owner() {
				out = append(out, g)
			}
		}
		return out, nil
	}

	byGrantee, err := s.repo.ListByGrantee(ctx, p.Owner())
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(byGrantee))
	out := make([]Grant, 0, len(byGrantee))
	for _, g := range byGrantee {
		if !g.ExpiresAt.IsZero() && !now.Before(g.ExpiresAt) {
			continue
		}
		seen[g.ID] = struct{}{}
		out = append(out, g)
	}

	if ownerLister, ok := s.repo.(interface {
		ListByOwner(ctx context.Context, owner ids.Owner) ([]Grant, error)
	}); ok {
		byOwner, err := ownerLister.ListByOwner(ctx, p.Owner())
		if err == nil {
			for _, g := range byOwner {
				if _, dup := seen[g.ID]; dup {
					continue
				}
				if !g.ExpiresAt.IsZero() && !now.Before(g.ExpiresAt) {
					continue
				}
				out = append(out, g)
			}
		}
	}
	return out, nil
}

// CheckAccess resolves whether caller has access to resource via ownership or an active grant.
func (s *DefaultService) CheckAccess(ctx context.Context, caller ids.Owner, resource ids.NodeKey) (AccessDecision, error) {
	return s.CheckAccessPrincipal(ctx, auth.Principal{
		TenantID: caller.TenantID,
		UserID:   caller.UserID,
		Subject:  string(caller.UserID),
		Roles:    []string{auth.RoleUser},
	}, ResourceDesc{NodeKey: resource})
}

// CheckAccessPrincipal evaluates full 4-tier authorization for p accessing res.
func (s *DefaultService) CheckAccessPrincipal(ctx context.Context, p auth.Principal, res ResourceDesc) (AccessDecision, error) {
	dec, err := s.Authorize(ctx, AuthzRequest{
		Principal:  p,
		Resource:   res,
		Capability: CapConnect,
	})
	if err != nil {
		return AccessDecision{}, err
	}
	return AccessDecision{
		Allowed:         dec.Allowed,
		DecisionID:      dec.DecisionID,
		Preset:          dec.Preset,
		Role:            dec.Role,
		Capabilities:    dec.Capabilities,
		AllowedRoots:    dec.AllowedRoots,
		AllowedSessions: dec.AllowedSessions,
		AllowTerminal:   dec.AllowTerminal,
		GrantID:         dec.GrantID,
		MatchedRule:     dec.MatchedRule,
		Source:          dec.Source,
		Reason:          dec.Reason,
	}, nil
}

// SharedNodesFor implements mesh.SharedNodeLister for direct user grants.
func (s *DefaultService) SharedNodesFor(ctx context.Context, grantee ids.Owner) ([]ids.NodeKey, error) {
	grants, err := s.repo.ListByGrantee(ctx, grantee)
	if err != nil {
		return nil, err
	}
	now := s.clk.Now().UTC()
	seen := make(map[ids.NodeKey]struct{}, len(grants))
	out := make([]ids.NodeKey, 0, len(grants))
	for _, g := range grants {
		if !g.ExpiresAt.IsZero() && !now.Before(g.ExpiresAt) {
			continue
		}
		if g.Effect == EffectDeny {
			continue
		}
		if g.Resource.NodeID == "" {
			continue
		}
		if _, dup := seen[g.Resource]; dup {
			continue
		}
		seen[g.Resource] = struct{}{}
		out = append(out, g.Resource)
	}
	return out, nil
}

// SharedNodesForPrincipal evaluates which candidate resources p can access via
// user, group, role, tenant, label-selector, or L1 JWT embedded grants (respecting Deny-Overrides).
func (s *DefaultService) SharedNodesForPrincipal(ctx context.Context, p auth.Principal, candidates []ResourceDesc) ([]ids.NodeKey, error) {
	var out []ids.NodeKey
	seen := make(map[ids.NodeKey]struct{})
	for _, res := range candidates {
		dec, err := s.Authorize(ctx, AuthzRequest{
			Principal:  p,
			Resource:   res,
			Capability: CapConnect,
		})
		if err == nil && dec.Allowed {
			if _, dup := seen[res.NodeKey]; !dup {
				seen[res.NodeKey] = struct{}{}
				out = append(out, res.NodeKey)
			}
		}
	}
	return out, nil
}

// IssueTicket verifies ownership or active policy authorization (strictly Fail-Closed for
// ungranted admin/service unless AllowImplicitServiceAccess is enabled) and signs a
// short-lived Ed25519 role ticket populated with GrantID, DecisionID, AllowTerminal,
// Capabilities, and Preset.
func (s *DefaultService) IssueTicket(ctx context.Context, p auth.Principal, node ids.NodeKey, sessionID string) (string, TicketClaims, error) {
	return s.IssueTicketForResource(ctx, p, ResourceDesc{NodeKey: node}, sessionID)
}

// IssueTicketForResource is the ResourceDesc-aware variant of IssueTicket (supports
// label selectors, externalId matching, banned checks, and protocol/capability enforcement).
func (s *DefaultService) IssueTicketForResource(ctx context.Context, p auth.Principal, res ResourceDesc, sessionID string) (string, TicketClaims, error) {
	dec, err := s.Authorize(ctx, AuthzRequest{
		Principal:  p,
		Resource:   res,
		Capability: CapConnect,
		SessionID:  sessionID,
	})
	if err != nil {
		return "", TicketClaims{}, err
	}
	if !dec.Allowed {
		return "", TicketClaims{}, auth.ErrForbidden
	}

	allowedSessions := dec.AllowedSessions
	if sessionID != "" {
		if len(allowedSessions) > 0 && !containsString(allowedSessions, sessionID) {
			return "", TicketClaims{}, auth.ErrForbidden
		}
		if len(allowedSessions) == 0 {
			allowedSessions = []string{sessionID}
		}
	}

	claims := TicketClaims{
		Node:            res.NodeKey,
		Subject:         p.Owner(),
		Role:            dec.Role,
		Preset:          dec.Preset,
		GrantID:         dec.GrantID,
		DecisionID:      dec.DecisionID,
		AllowTerminal:   dec.AllowTerminal,
		Capabilities:    dec.Capabilities,
		AllowedSessions: allowedSessions,
		AllowedPaths:    dec.AllowedRoots,
		ExpiresAt:       s.clk.Now().UTC().Add(s.ticketTTL),
	}
	tok, err := s.signer.Sign(claims)
	if err != nil {
		return "", TicketClaims{}, err
	}
	return tok, claims, nil
}

func parseScopes(scopes []string, role Role) (roots []string, sessions []string, allowTerminal bool) {
	allowTerminal = role == RoleOwner
	for _, sc := range scopes {
		sc = strings.TrimSpace(sc)
		switch {
		case strings.HasPrefix(sc, "allowedRoots:"):
			roots = append(roots, strings.TrimPrefix(sc, "allowedRoots:"))
		case strings.HasPrefix(sc, "root:"):
			roots = append(roots, strings.TrimPrefix(sc, "root:"))
		case strings.HasPrefix(sc, "path:"):
			roots = append(roots, strings.TrimPrefix(sc, "path:"))
		case strings.HasPrefix(sc, "sessions:"):
			sessions = append(sessions, strings.TrimPrefix(sc, "sessions:"))
		case sc == "allowTerminal" || sc == "terminal:allow" || sc == "allowTerminal:true":
			allowTerminal = true
		case sc == "allowTerminal:false" || sc == "terminal:deny":
			allowTerminal = false
		}
	}
	return roots, sessions, allowTerminal
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

// Helper to ensure errors package is referenced cleanly.
var _ = errors.Is
