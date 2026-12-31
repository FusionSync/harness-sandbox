package grant

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

// AuthzRequest is the canonical authorization query input across all 4 tiers.
type AuthzRequest struct {
	Principal  auth.Principal `json:"principal"`
	Resource   ResourceDesc   `json:"resource"`
	Capability string         `json:"capability,omitempty"`
	Protocol   string         `json:"protocol,omitempty"`
	SessionID  string         `json:"sessionId,omitempty"`
}

// AuthzOutcome classifies an Authorizer decision.
type AuthzOutcome string

const (
	OutcomeAbstain AuthzOutcome = "abstain"
	OutcomeAllow   AuthzOutcome = "allow"
	OutcomeDeny    AuthzOutcome = "deny"
)

// AuthzDecision is the full structured verdict returned by Authorizer / ChainAuthorizer.
type AuthzDecision struct {
	Outcome         AuthzOutcome `json:"outcome"`
	Allowed         bool         `json:"allowed"`
	DecisionID      string       `json:"decisionId"`
	Preset          Preset       `json:"preset,omitempty"`
	Role            Role         `json:"role,omitempty"`
	Capabilities    []string     `json:"capabilities,omitempty"`
	Protocols       []string     `json:"protocols,omitempty"`
	AllowedRoots    []string     `json:"allowedRoots,omitempty"`
	AllowedSessions []string     `json:"allowedSessions,omitempty"`
	AllowTerminal   bool         `json:"allowTerminal"`
	GrantID         string       `json:"grantId,omitempty"`
	MatchedRule     string       `json:"matchedRule,omitempty"`
	Source          PolicySource `json:"source"`
	Reason          string       `json:"reason"`
}

// Authorizer is the pluggable authorization port implemented by local, JWT, push,
// and L3 enterprise PolicyWebhook authorizers.
type Authorizer interface {
	Name() string
	Authorize(ctx context.Context, req AuthzRequest) (AuthzDecision, error)
}

// ChainConfig configures ChainAuthorizer.
type ChainConfig struct {
	Repo                       Repository
	Revocations                *RevocationStore
	Webhook                    Authorizer // optional L3 PolicyWebhookAuthorizer
	Clock                      clock.Clock
	AllowImplicitServiceAccess bool // default false (Fail-Closed!)
}

// ChainAuthorizer enforces the Deny-Overrides Iron Law across all 4 progressive tiers:
//
//	Revocation / Banned / Explicit Deny  >  L2 Push  >  L1 JWT  >  L0 Local (Owner / Bindings)
//
// When an optional L3 PolicyWebhookAuthorizer is configured, its deny or fail-closed
// verdict cannot be overridden by lower-priority allows.
type ChainAuthorizer struct {
	repo                       Repository
	revocations                *RevocationStore
	webhook                    Authorizer
	clk                        clock.Clock
	allowImplicitServiceAccess bool
}

// NewChainAuthorizer constructs a ChainAuthorizer.
func NewChainAuthorizer(cfg ChainConfig) *ChainAuthorizer {
	clk := cfg.Clock
	if clk == nil {
		clk = clock.Real()
	}
	return &ChainAuthorizer{
		repo:                       cfg.Repo,
		revocations:                cfg.Revocations,
		webhook:                    cfg.Webhook,
		clk:                        clk,
		allowImplicitServiceAccess: cfg.AllowImplicitServiceAccess,
	}
}

// Name implements Authorizer.
func (c *ChainAuthorizer) Name() string { return "chain" }

// Authorize evaluates req against all tiers using strict Deny-Overrides precedence.
func (c *ChainAuthorizer) Authorize(ctx context.Context, req AuthzRequest) (AuthzDecision, error) {
	now := c.clk.Now().UTC()
	decID := newDecisionID()

	// 1. Banned node check (always deny).
	if req.Resource.Banned {
		return AuthzDecision{
			Outcome:     OutcomeDeny,
			Allowed:     false,
			DecisionID:  decID,
			MatchedRule: "node:banned",
			Source:      SourceRevocation,
			Reason:      "target node is administratively banned",
		}, nil
	}

	// 2. Kill Switch / Revocation check (overrides unexpired JWTs and local grants).
	if revoked, reason := c.revocations.IsRevoked(req.Principal, now); revoked {
		return AuthzDecision{
			Outcome:     OutcomeDeny,
			Allowed:     false,
			DecisionID:  decID,
			MatchedRule: "principal:revoked",
			Source:      SourceRevocation,
			Reason:      reason,
		}, nil
	}

	// 3. Target protocol capability check (if caller specifies a protocol and node advertises capabilities).
	if req.Protocol != "" && !ResourceSupportsProtocol(req.Resource.Capabilities, req.Protocol) {
		return AuthzDecision{
			Outcome:     OutcomeDeny,
			Allowed:     false,
			DecisionID:  decID,
			MatchedRule: "resource:protocol_unsupported",
			Source:      SourceLocal,
			Reason:      fmt.Sprintf("target node does not advertise protocol capability %q", req.Protocol),
		}, nil
	}

	// 4. Load active repository bindings (both Push and Local).
	bindings, err := c.loadCandidateBindings(ctx, req.Resource.NodeKey)
	if err != nil {
		return AuthzDecision{}, err
	}

	var pushMatches, localMatches []Grant
	for _, g := range bindings {
		if !g.ExpiresAt.IsZero() && !now.Before(g.ExpiresAt) {
			continue
		}
		if !bindingMatchesPrincipal(g, req.Principal) || !bindingMatchesResource(g, req.Resource) {
			continue
		}
		if g.Source == SourcePush {
			pushMatches = append(pushMatches, g)
		} else {
			localMatches = append(localMatches, g)
		}
	}

	// Match L1 zero-callback JWT embedded grants.
	var jwtMatches []Grant
	for i, eg := range req.Principal.EmbeddedGrants {
		if !eg.ExpiresAt.IsZero() && !now.Before(eg.ExpiresAt) {
			continue
		}
		g := embeddedGrantToBinding(req.Principal, eg, i)
		if bindingMatchesResource(g, req.Resource) {
			jwtMatches = append(jwtMatches, g)
		}
	}

	// 5. DENY-OVERRIDES PASS across Push > JWT > Local (explicit Deny ALWAYS wins).
	for _, tier := range []struct {
		src  PolicySource
		list []Grant
	}{
		{SourcePush, pushMatches},
		{SourceJWT, jwtMatches},
		{SourceLocal, localMatches},
	} {
		for _, g := range tier.list {
			if g.Effect == EffectDeny && denyAppliesToRequest(g, req) {
				return AuthzDecision{
					Outcome:     OutcomeDeny,
					Allowed:     false,
					DecisionID:  decID,
					GrantID:     g.ID,
					MatchedRule: g.ID,
					Source:      tier.src,
					Reason:      fmt.Sprintf("explicit deny binding %s (%s)", g.ID, tier.src),
				}, nil
			}
		}
	}

	// 6. Optional L3 Enterprise Policy Webhook (authoritative: Deny/Fail-Closed cannot be bypassed).
	if c.webhook != nil {
		wDec, wErr := c.webhook.Authorize(ctx, req)
		if wErr != nil {
			return AuthzDecision{
				Outcome:     OutcomeDeny,
				Allowed:     false,
				DecisionID:  decID,
				MatchedRule: "policy_webhook:error",
				Source:      SourceWebhook,
				Reason:      fmt.Sprintf("policy webhook error (fail-closed): %v", wErr),
			}, nil
		}
		wDec.DecisionID = decID
		if wDec.Outcome == OutcomeDeny {
			wDec.Allowed = false
			if wDec.Source == "" {
				wDec.Source = SourceWebhook
			}
			return wDec, nil
		}
		if wDec.Outcome == OutcomeAllow {
			if !decisionSatisfiesRequest(wDec, req) {
				return AuthzDecision{
					Outcome:     OutcomeDeny,
					Allowed:     false,
					DecisionID:  decID,
					Preset:      wDec.Preset,
					Role:        wDec.Role,
					MatchedRule: wDec.MatchedRule,
					Source:      SourceWebhook,
					Reason:      "policy webhook grant does not permit requested capability/protocol/session",
				}, nil
			}
			return wDec, nil
		}
	}

	// 7. ALLOW PRIORITY PASS: Push > JWT > Local (Owner / Local Bindings).
	if dec, ok := evaluateAllowBindings(pushMatches, req, SourcePush, decID); ok {
		return dec, nil
	}
	if dec, ok := evaluateAllowBindings(jwtMatches, req, SourceJWT, decID); ok {
		return dec, nil
	}

	// Owner access (unless explicitly denied above).
	if req.Resource.NodeKey.Owner != (ids.Owner{}) && req.Principal.Owner() == req.Resource.NodeKey.Owner {
		ownerDef, _ := LookupPreset(PresetOwner)
		ownerDec := AuthzDecision{
			Outcome:       OutcomeAllow,
			Allowed:       true,
			DecisionID:    decID,
			Preset:        PresetOwner,
			Role:          RoleOwner,
			Capabilities:  ownerDef.Capabilities,
			AllowTerminal: true,
			MatchedRule:   "owner:" + string(req.Resource.NodeKey.NodeID),
			Source:        SourceOwner,
			Reason:        "resource owner",
		}
		if decisionSatisfiesRequest(ownerDec, req) {
			return ownerDec, nil
		}
	}

	if dec, ok := evaluateAllowBindings(localMatches, req, SourceLocal, decID); ok {
		return dec, nil
	}

	// Explicit opt-in service access (disabled by default: Fail-Closed).
	if c.allowImplicitServiceAccess && (req.Principal.HasRole(auth.RoleService) || req.Principal.HasRole(auth.RoleAdmin)) {
		def, _ := LookupPreset(PresetAgentLocked)
		dec := AuthzDecision{
			Outcome:       OutcomeAllow,
			Allowed:       true,
			DecisionID:    decID,
			Preset:        PresetAgentLocked,
			Role:          RoleAppLocked,
			Capabilities:  def.Capabilities,
			AllowTerminal: false,
			MatchedRule:   "service:implicit_opt_in",
			Source:        SourceLocal,
			Reason:        "explicit allowImplicitServiceAccess enabled",
		}
		if decisionSatisfiesRequest(dec, req) {
			return dec, nil
		}
	}

	// 8. Default Fail-Closed deny.
	return AuthzDecision{
		Outcome:     OutcomeDeny,
		Allowed:     false,
		DecisionID:  decID,
		MatchedRule: "default:deny",
		Source:      SourceLocal,
		Reason:      "no matching allow policy (default deny)",
	}, nil
}

func (c *ChainAuthorizer) loadCandidateBindings(ctx context.Context, nodeKey ids.NodeKey) ([]Grant, error) {
	if c.repo == nil {
		return nil, nil
	}
	if br, ok := c.repo.(BindingRepository); ok {
		return br.ListAll(ctx)
	}
	return c.repo.ListByResource(ctx, nodeKey)
}

func evaluateAllowBindings(matches []Grant, req AuthzRequest, src PolicySource, decID string) (AuthzDecision, bool) {
	var partialDenyReason string
	for _, g := range matches {
		if g.Effect == EffectDeny {
			continue
		}
		var explicitAllowTerm *bool
		if hasExplicitAllowTerminalScope(g.Scopes) {
			v := true
			explicitAllowTerm = &v
		} else if hasExplicitTerminalDeny(g.Scopes) {
			v := false
			explicitAllowTerm = &v
		}
		preset, role, caps, allowTerm := ResolveEffectivePolicy(g.Preset, g.Role, g.Capabilities, g.Scopes, explicitAllowTerm)
		roots, sessions, _ := parseScopes(g.Scopes, role)
		dec := AuthzDecision{
			Outcome:         OutcomeAllow,
			Allowed:         true,
			DecisionID:      decID,
			Preset:          preset,
			Role:            role,
			Capabilities:    caps,
			Protocols:       append([]string(nil), g.Protocols...),
			AllowedRoots:    roots,
			AllowedSessions: sessions,
			AllowTerminal:   allowTerm,
			GrantID:         g.ID,
			MatchedRule:     g.ID,
			Source:          src,
			Reason:          fmt.Sprintf("matched %s allow binding %s (preset=%s)", src, g.ID, preset),
		}
		if decisionSatisfiesRequest(dec, req) {
			return dec, true
		}
		partialDenyReason = fmt.Sprintf("binding %s matched resource but denied requested capability/protocol/session", g.ID)
	}
	_ = partialDenyReason
	return AuthzDecision{}, false
}

func decisionSatisfiesRequest(dec AuthzDecision, req AuthzRequest) bool {
	if req.Capability != "" {
		if req.Capability == CapTerminalExec && !dec.AllowTerminal {
			return false
		}
		if !containsString(dec.Capabilities, req.Capability) {
			return false
		}
	}
	if req.Protocol != "" && !MatchProtocol(dec.Protocols, req.Protocol) {
		return false
	}
	if req.SessionID != "" && len(dec.AllowedSessions) > 0 && !containsString(dec.AllowedSessions, req.SessionID) {
		return false
	}
	return true
}

func denyAppliesToRequest(g Grant, req AuthzRequest) bool {
	// If the deny rule restricts specific capabilities or protocols, check overlap;
	// otherwise an unscoped deny blocks all operations on the resource.
	if len(g.Capabilities) > 0 && req.Capability != "" {
		if !containsString(g.Capabilities, req.Capability) {
			return false
		}
	}
	if len(g.Protocols) > 0 && req.Protocol != "" {
		if !MatchProtocol(g.Protocols, req.Protocol) {
			return false
		}
	}
	return true
}

func bindingMatchesPrincipal(g Grant, p auth.Principal) bool {
	if g.Subject == nil {
		return g.Grantee == p.Owner()
	}
	if g.Subject.TenantID != "" && g.Subject.TenantID != p.TenantID {
		return false
	}
	switch g.Subject.Type {
	case SubjectUser, "":
		return ids.UserID(g.Subject.ID) == p.UserID
	case SubjectGroup:
		return g.Subject.ID != "" && p.HasGroup(g.Subject.ID)
	case SubjectRole:
		return g.Subject.ID != "" && p.HasRole(g.Subject.ID)
	case SubjectTenant:
		return g.Subject.ID == "" || g.Subject.ID == "*" || ids.TenantID(g.Subject.ID) == p.TenantID
	case SubjectService:
		if !p.HasRole(auth.RoleService) {
			return false
		}
		return g.Subject.ID == "" || g.Subject.ID == "*" || g.Subject.ID == p.Subject || ids.UserID(g.Subject.ID) == p.UserID
	default:
		return false
	}
}

func bindingMatchesResource(g Grant, res ResourceDesc) bool {
	if g.Selector == nil {
		return g.Resource == res.NodeKey
	}
	sel := g.Selector
	hasCriterion := false

	// Enforce tenant boundary for label/externalId selectors.
	bindingTenant := g.Resource.Owner.TenantID
	if bindingTenant == "" {
		bindingTenant = g.CreatedBy.TenantID
	}
	if bindingTenant == "" && g.Subject != nil {
		bindingTenant = g.Subject.TenantID
	}
	if bindingTenant != "" && res.NodeKey.Owner.TenantID != "" && bindingTenant != res.NodeKey.Owner.TenantID {
		return false
	}

	if sel.NodeKey.NodeID != "" {
		hasCriterion = true
		if sel.NodeKey.Owner != (ids.Owner{}) {
			if sel.NodeKey != res.NodeKey {
				return false
			}
		} else if sel.NodeKey.NodeID != res.NodeKey.NodeID {
			return false
		}
	}
	if sel.ExternalID != "" {
		hasCriterion = true
		if res.ExternalID != sel.ExternalID {
			return false
		}
	}
	if len(sel.Labels) > 0 {
		hasCriterion = true
		for k, v := range sel.Labels {
			if res.Labels == nil || res.Labels[k] != v {
				return false
			}
		}
	}
	return hasCriterion
}

func embeddedGrantToBinding(p auth.Principal, eg auth.EmbeddedGrant, idx int) Grant {
	eff := EffectAllow
	if strings.EqualFold(strings.TrimSpace(eg.Effect), string(EffectDeny)) {
		eff = EffectDeny
	}
	var scopes []string
	for _, r := range eg.AllowedRoots {
		scopes = append(scopes, "allowedRoots:"+r)
	}
	for _, s := range eg.AllowedSessions {
		scopes = append(scopes, "sessions:"+s)
	}
	if eg.AllowTerminal != nil {
		if *eg.AllowTerminal {
			scopes = append(scopes, "allowTerminal:true")
		} else {
			scopes = append(scopes, "allowTerminal:false")
		}
	}
	sel := &ResourceSelector{
		ExternalID: ids.ExternalID(eg.ExternalID),
		Labels:     eg.Labels,
	}
	if eg.NodeID != "" {
		sel.NodeKey = ids.NodeKey{NodeID: ids.NodeID(eg.NodeID)}
	}
	return Grant{
		ID: fmt.Sprintf("jwt_grant_%d", idx),
		Subject: &SubjectRef{
			TenantID: p.TenantID,
			Type:     SubjectUser,
			ID:       string(p.UserID),
		},
		Selector:     sel,
		Preset:       Preset(eg.Preset),
		Role:         Role(eg.Role),
		Capabilities: eg.Capabilities,
		Protocols:    eg.Protocols,
		Scopes:       scopes,
		Effect:       eff,
		Source:       SourceJWT,
		ExpiresAt:    eg.ExpiresAt,
	}
}

func hasExplicitAllowTerminalScope(scopes []string) bool {
	for _, sc := range scopes {
		sc = strings.TrimSpace(sc)
		if sc == "allowTerminal" || sc == "terminal:allow" || sc == "allowTerminal:true" {
			return true
		}
	}
	return false
}

func newDecisionID() string {
	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	return "dec_" + hex.EncodeToString(buf)
}
