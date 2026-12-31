package grant

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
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
	Role            Role
	AllowedRoots    []string
	AllowedSessions []string
	AllowTerminal   bool
	GrantID         string
}

// DefaultService implements grant.Service plus cross-user authorization helpers.
type DefaultService struct {
	repo      Repository
	signer    Signer
	clk       clock.Clock
	ticketTTL time.Duration
}

// NewService creates a DefaultService.
func NewService(repo Repository, signer Signer, clk clock.Clock) *DefaultService {
	if clk == nil {
		clk = clock.Real()
	}
	return &DefaultService{
		repo:      repo,
		signer:    signer,
		clk:       clk,
		ticketTTL: DefaultTicketTTL,
	}
}

// Create stores a new cross-user sharing grant. Only the resource owner (or admin/service) may create grants.
func (s *DefaultService) Create(ctx context.Context, p auth.Principal, g Grant) (Grant, error) {
	if err := ids.ValidateNodeKey(g.Resource); err != nil {
		return Grant{}, err
	}
	if err := ids.ValidateOwner(g.Grantee); err != nil {
		return Grant{}, err
	}
	if p.Owner() != g.Resource.Owner && !p.HasRole(auth.RoleAdmin) && !p.HasRole(auth.RoleService) {
		return Grant{}, auth.ErrForbidden
	}
	if g.Role == "" {
		g.Role = RoleGuest
	}
	switch g.Role {
	case RoleOwner, RoleAppLocked, RoleGuest:
	default:
		return Grant{}, fmt.Errorf("grant: unsupported role %q", g.Role)
	}
	now := s.clk.Now().UTC()
	if g.ID == "" {
		buf := make([]byte, 12)
		_, _ = rand.Read(buf)
		g.ID = "grt_" + hex.EncodeToString(buf)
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

// Revoke removes a grant immediately after verifying ownership.
func (s *DefaultService) Revoke(ctx context.Context, p auth.Principal, id string) error {
	if id == "" {
		return ErrNotFound
	}
	// Verify ownership unless service/admin.
	if !p.HasRole(auth.RoleAdmin) && !p.HasRole(auth.RoleService) {
		owned, err := s.List(ctx, p)
		if err != nil {
			return err
		}
		found := false
		for _, g := range owned {
			if g.ID == id {
				if g.Resource.Owner != p.Owner() {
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

// List returns active grants granted to p (and, if repo supports listing by owner, grants issued by p).
func (s *DefaultService) List(ctx context.Context, p auth.Principal) ([]Grant, error) {
	now := s.clk.Now().UTC()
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

	// If repository also supports ListByOwner, include grants created by this owner.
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
	if caller == resource.Owner {
		return AccessDecision{
			Allowed:       true,
			Role:          RoleOwner,
			AllowTerminal: true,
		}, nil
	}
	grants, err := s.repo.ListByResource(ctx, resource)
	if err != nil {
		return AccessDecision{}, err
	}
	now := s.clk.Now().UTC()
	for _, g := range grants {
		if g.Grantee != caller {
			continue
		}
		if !g.ExpiresAt.IsZero() && !now.Before(g.ExpiresAt) {
			continue
		}
		roots, sessions, allowTerm := parseScopes(g.Scopes, g.Role)
		return AccessDecision{
			Allowed:         true,
			Role:            g.Role,
			AllowedRoots:    roots,
			AllowedSessions: sessions,
			AllowTerminal:   allowTerm,
			GrantID:         g.ID,
		}, nil
	}
	return AccessDecision{Allowed: false}, nil
}

// SharedNodesFor implements mesh.SharedNodeLister so mesh can list shared devices without importing grant.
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
		if _, dup := seen[g.Resource]; dup {
			continue
		}
		seen[g.Resource] = struct{}{}
		out = append(out, g.Resource)
	}
	return out, nil
}

// IssueTicket verifies ownership or active grant and signs a short-lived Ed25519 role ticket.
func (s *DefaultService) IssueTicket(ctx context.Context, p auth.Principal, node ids.NodeKey, sessionID string) (string, TicketClaims, error) {
	dec, err := s.CheckAccess(ctx, p.Owner(), node)
	if err != nil {
		return "", TicketClaims{}, err
	}
	if !dec.Allowed && !p.HasRole(auth.RoleAdmin) && !p.HasRole(auth.RoleService) {
		return "", TicketClaims{}, auth.ErrForbidden
	}
	role := dec.Role
	if !dec.Allowed {
		role = RoleAppLocked
	}

	// Enforce session scope if grant restricts allowed sessions.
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
		Node:            node,
		Subject:         p.Owner(),
		Role:            role,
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
