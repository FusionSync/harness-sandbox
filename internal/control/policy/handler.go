package policy

import (
	"context"

	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
)

// EvalFunc invokes the core policy engine's standard priority ACL evaluation pipeline:
// source precedence (admin=100 > external=50 > owner=10), Deny-Overrides, expiration
// filtering, and strictest condition intersection.
type EvalFunc func(ctx context.Context, req EvalRequest) (EvalDecision, error)

// TicketRequest carries resolved evaluation details for a domain handler's EnrichTicket hook.
type TicketRequest struct {
	SubjectID  string
	NodeID     string
	OwnerID    string
	Domain     string
	SessionID  string
	Actions    []string
	Allow      []string
	Deny       []string
	Rules      []TicketActionRule
	Conditions Conditions
	IsOwner    bool
}

// DomainHandler defines per-module policy hooks registered by in-process Go capability modules.
// Keeping these callbacks behind DomainHandler ensures internal/control/policy stays 100%
// domain-agnostic with zero hardcoded business rules or domain defaults.
//
// Dynamically registered external domains (POST /v1/policy/capabilities) operate without a
// Go DomainHandler and automatically use BaseDomainHandler semantics (generic ACL + wildcard
// matching + default owner allow).
type DomainHandler interface {
	// ValidateRule validates domain-specific constraints before creating or updating a rule.
	ValidateRule(ctx context.Context, rule *store.PolicyRule) error

	// Evaluate wraps authorization evaluation for the module's domain. Calling next(ctx, req)
	// runs the base priority ACL evaluator (Deny-Overrides, expiration, condition intersection).
	// Modules may apply domain-specific resource checks, custom condition checks, and default
	// ownership policies around next(ctx, req).
	Evaluate(ctx context.Context, req EvalRequest, next EvalFunc) (EvalDecision, error)

	// EnrichTicket attaches domain-specific claims to claims before Ed25519 ticket signing.
	EnrichTicket(ctx context.Context, req TicketRequest, decision EvalDecision, claims map[string]any) error
}

// BaseDomainHandler provides safe default implementations of DomainHandler so capability
// modules can embed it and override only the hooks they need.
type BaseDomainHandler struct{}

// ValidateRule accepts any structurally valid rule by default.
func (BaseDomainHandler) ValidateRule(context.Context, *store.PolicyRule) error {
	return nil
}

// Evaluate delegates to the base ACL pipeline and applies default same-owner allow when
// no explicit rule matched. Explicit Deny rules always override.
func (BaseDomainHandler) Evaluate(ctx context.Context, req EvalRequest, next EvalFunc) (EvalDecision, error) {
	dec, err := next(ctx, req)
	if err != nil {
		return EvalDecision{}, err
	}
	if !dec.Allowed && !dec.ExplicitDeny && dec.IsOwner && dec.Reason == "default_deny" {
		return EvalDecision{
			Allowed: true,
			IsOwner: true,
			Reason:  "owner_default_allow",
		}, nil
	}
	return dec, nil
}

// EnrichTicket is a no-op by default.
func (BaseDomainHandler) EnrichTicket(context.Context, TicketRequest, EvalDecision, map[string]any) error {
	return nil
}
