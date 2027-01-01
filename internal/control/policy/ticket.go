package policy

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

// TicketActionRule summarizes the resolved decision for one action inside a signed policy ticket.
type TicketActionRule struct {
	Action     string     `json:"action"`
	Effect     string     `json:"effect"` // "allow" | "deny"
	Reason     string     `json:"reason,omitempty"`
	Conditions Conditions `json:"conditions,omitempty"`
}

// TicketClaims is the JWT payload signed by the control plane (EdDSA) and verified offline
// by any remote capability-domain Policy Enforcement Point (PEP).
type TicketClaims struct {
	Domain       string             `json:"domain"`
	NodeID       string             `json:"node_id"`
	OwnerID      string             `json:"owner_id"`
	IsOwner      bool               `json:"is_owner"`
	SessionID    string             `json:"session_id,omitempty"`
	Allow        []string           `json:"allow,omitempty"`
	Deny         []string           `json:"deny,omitempty"`
	Conditions   Conditions         `json:"conditions,omitempty"`
	Rules        []TicketActionRule `json:"rules,omitempty"`
	DomainClaims map[string]any     `json:"domain_claims,omitempty"`
	jwt.RegisteredClaims
}

// TicketSigner signs and verifies short-lived Ed25519 policy tickets using golang-jwt/jwt/v5.
type TicketSigner struct {
	pub  ed25519.PublicKey
	priv ed25519.PrivateKey
	clk  clock.Clock
}

// NewTicketSigner creates an Ed25519 TicketSigner (generates a fresh keypair when priv is nil).
func NewTicketSigner(pub ed25519.PublicKey, priv ed25519.PrivateKey, clk clock.Clock) (*TicketSigner, error) {
	if clk == nil {
		clk = clock.Real()
	}
	if len(priv) == 0 {
		var err error
		pub, priv, err = ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, fmt.Errorf("policy: generate ed25519 key: %w", err)
		}
	} else if len(pub) == 0 {
		pub = priv.Public().(ed25519.PublicKey)
	}
	return &TicketSigner{pub: pub, priv: priv, clk: clk}, nil
}

// PublicKeyBase64 returns the raw 32-byte Ed25519 public key encoded in base64 (for offline PEP verification).
func (s *TicketSigner) PublicKeyBase64() string {
	return base64.StdEncoding.EncodeToString(s.pub)
}

// Sign signs TicketClaims as a compact EdDSA JWT.
func (s *TicketSigner) Sign(claims TicketClaims) (string, error) {
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	return tok.SignedString(s.priv)
}

// Verify parses and verifies an EdDSA policy ticket.
func (s *TicketSigner) Verify(tokenStr string) (TicketClaims, error) {
	var claims TicketClaims
	parsed, err := jwt.ParseWithClaims(tokenStr, &claims, func(token *jwt.Token) (any, error) {
		if _, ok := token.Method.(*jwt.SigningMethodEd25519); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return s.pub, nil
	}, jwt.WithTimeFunc(func() time.Time { return s.clk.Now().UTC() }))
	if err != nil || !parsed.Valid {
		return TicketClaims{}, errors.New("policy: invalid or expired ticket")
	}
	return claims, nil
}

// IssueTicket evaluates all matched rules for (subjectID, domain, nodeID), invokes any
// registered DomainHandler.EnrichTicket hook, and signs the effective capabilities and
// intersected conditions into a short-lived Ed25519 JWT for offline PEP enforcement.
//
// Callers MUST specify an explicit non-empty capability domain; no domain fallback exists.
func (e *Engine) IssueTicket(
	ctx context.Context,
	subjectID uuid.UUID,
	nodeID uuid.UUID,
	ownerID uuid.UUID,
	domain string,
	sessionID string,
	ttl time.Duration,
) (string, TicketClaims, error) {
	if e.signer == nil {
		return "", TicketClaims{}, errors.New("policy: ticket signer not configured")
	}
	domain = strings.TrimSpace(domain)
	if domain == "" || domain == "*" {
		return "", TicketClaims{}, ErrDomainRequired
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	if ttl > time.Hour {
		ttl = time.Hour
	}

	// Determine the set of actions to evaluate: all capabilities registered in domain + any explicit rule actions.
	actionSet := make(map[string]struct{})
	if dc, ok := e.registry.Get(domain); ok {
		for _, c := range dc.Capabilities {
			if c.Action != "*" {
				actionSet[c.Action] = struct{}{}
			}
		}
	}
	now := e.clk.Now().UTC()
	candidates, err := e.fetchCandidateRules(ctx, domain, subjectID.String(), store.PolicyResourceNode, nodeID.String(), now)
	if err != nil {
		return "", TicketClaims{}, err
	}
	for _, r := range candidates {
		if r.Action != "*" {
			actionSet[r.Action] = struct{}{}
		}
	}
	if len(actionSet) == 0 {
		actionSet["*"] = struct{}{}
	}

	actions := make([]string, 0, len(actionSet))
	for a := range actionSet {
		actions = append(actions, a)
	}
	sort.Strings(actions)

	var (
		allowedActions []string
		deniedActions  []string
		actionRules    []TicketActionRule
		allAllowRules  []store.PolicyRule
	)
	for _, r := range candidates {
		if r.Effect == store.PolicyEffectAllow {
			allAllowRules = append(allAllowRules, r)
		}
	}

	for _, act := range actions {
		dec, err := e.Evaluate(ctx, EvalRequest{
			SubjectID:    subjectID,
			Domain:       domain,
			ResourceType: store.PolicyResourceNode,
			ResourceID:   nodeID.String(),
			OwnerID:      ownerID,
			Action:       act,
		})
		if err != nil {
			return "", TicketClaims{}, err
		}
		if dec.Allowed {
			allowedActions = append(allowedActions, act)
			actionRules = append(actionRules, TicketActionRule{
				Action:     act,
				Effect:     store.PolicyEffectAllow,
				Conditions: dec.Conditions,
			})
		} else {
			deniedActions = append(deniedActions, act)
			actionRules = append(actionRules, TicketActionRule{
				Action: act,
				Effect: store.PolicyEffectDeny,
				Reason: dec.Reason,
			})
		}
	}

	isOwner := ownerID != uuid.Nil && ownerID == subjectID
	if !isOwner && len(allowedActions) == 0 {
		return "", TicketClaims{}, ErrTicketDenied
	}

	var topCond Conditions
	if !isOwner && len(allAllowRules) > 0 {
		topCond, _ = intersectConditions(allAllowRules)
	}

	summaryDecision := EvalDecision{
		Allowed:    isOwner || len(allowedActions) > 0,
		IsOwner:    isOwner,
		Conditions: topCond,
	}

	var enriched map[string]any
	if handler := e.registry.Handler(domain); handler != nil {
		enriched = make(map[string]any)
		tReq := TicketRequest{
			SubjectID:  subjectID.String(),
			NodeID:     nodeID.String(),
			OwnerID:    ownerID.String(),
			Domain:     domain,
			SessionID:  sessionID,
			Actions:    append([]string(nil), actions...),
			Allow:      append([]string(nil), allowedActions...),
			Deny:       append([]string(nil), deniedActions...),
			Rules:      append([]TicketActionRule(nil), actionRules...),
			Conditions: topCond,
			IsOwner:    isOwner,
		}
		if err := handler.EnrichTicket(ctx, tReq, summaryDecision, enriched); err != nil {
			return "", TicketClaims{}, err
		}
		if len(enriched) == 0 {
			enriched = nil
		}
	}

	exp := now.Add(ttl)
	claims := TicketClaims{
		Domain:       domain,
		NodeID:       nodeID.String(),
		OwnerID:      ownerID.String(),
		IsOwner:      isOwner,
		SessionID:    sessionID,
		Allow:        allowedActions,
		Deny:         deniedActions,
		Conditions:   topCond,
		Rules:        actionRules,
		DomainClaims: enriched,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        store.NewUUIDv7().String(),
			Subject:   subjectID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}
	signed, err := e.signer.Sign(claims)
	if err != nil {
		return "", TicketClaims{}, err
	}
	return signed, claims, nil
}
