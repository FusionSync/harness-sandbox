package instance

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/harness-sandbox/harness-sandbox/internal/control/policy"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
)

// PolicyDomain is the capability domain owned by the compute instance module.
const (
	PolicyDomain = "compute"

	ActionAll       = "*"
	ActionCreate    = "create"
	ActionStart     = "start"
	ActionStop      = "stop"
	ActionSuspend   = "suspend"
	ActionWake      = "wake"
	ActionLifecycle = "lifecycle"
	ActionProxy     = "proxy"
	ActionDelete    = "delete"
)

var validComputeActions = map[string]bool{
	ActionAll:       true,
	ActionCreate:    true,
	ActionStart:     true,
	ActionStop:      true,
	ActionSuspend:   true,
	ActionWake:      true,
	ActionLifecycle: true,
	ActionProxy:     true,
	ActionDelete:    true,
}

// PolicyCapabilities returns the capability catalog owned by internal/control/instance.
func PolicyCapabilities() policy.DomainCapabilities {
	return policy.DomainCapabilities{
		Domain:      PolicyDomain,
		Description: "Isolated instance lifecycle, Click-to-Wake, and data-plane proxy",
		Capabilities: []policy.CapabilityDefinition{
			{Action: ActionAll, Label: "All Compute Actions", Description: "All compute instance actions"},
			{Action: ActionCreate, Label: "Create Instance", Description: "Provision a new isolated compute instance"},
			{Action: ActionStart, Label: "Start Instance", Description: "Start a stopped or suspended compute instance"},
			{Action: ActionStop, Label: "Stop Instance", Description: "Stop a running compute instance"},
			{Action: ActionWake, Label: "Wake Instance", Description: "Trigger Click-to-Wake on a suspended instance"},
			{Action: ActionLifecycle, Label: "Manage Lifecycle", Description: "Start, suspend, stop, or delete an instance"},
			{Action: ActionProxy, Label: "Data-Plane Proxy", Description: "Access instance HTTP/WS data-plane proxy"},
			{Action: ActionDelete, Label: "Delete Instance", Description: "Destroy a compute instance and archive its linked node"},
		},
	}
}

// RegisterPolicy registers the "compute" capability catalog and computeDomainHandler callbacks
// into the domain-agnostic policy.Engine.
func RegisterPolicy(engine *policy.Engine) error {
	if engine == nil {
		return nil
	}
	return engine.RegisterModule(PolicyCapabilities(), NewDomainHandler())
}

type computeDomainHandler struct {
	policy.BaseDomainHandler
}

// NewDomainHandler constructs the compute instance module's policy.DomainHandler.
func NewDomainHandler() policy.DomainHandler {
	return &computeDomainHandler{}
}

// ValidateRule enforces valid compute actions and resource types on policy rules in the "compute" domain.
func (h *computeDomainHandler) ValidateRule(_ context.Context, rule *store.PolicyRule) error {
	act := strings.TrimSpace(rule.Action)
	if !validComputeActions[act] {
		return fmt.Errorf("%w: unsupported compute action %q", policy.ErrInvalidRule, act)
	}
	if rule.ResourceType != store.PolicyResourceInstance && rule.ResourceType != store.PolicyResourceAny {
		return fmt.Errorf("%w: compute policy rules must target resource_type 'instance' or '*'", policy.ErrInvalidRule)
	}
	return nil
}

// Evaluate delegates standard priority ACL (admin > external > owner, Deny-Overrides,
// expiration) to next(ctx, req) and handles same-owner implicit compute instance access
// inside the instance module.
func (h *computeDomainHandler) Evaluate(ctx context.Context, req policy.EvalRequest, next policy.EvalFunc) (policy.EvalDecision, error) {
	dec, err := next(ctx, req)
	if err != nil {
		return policy.EvalDecision{}, err
	}
	if dec.ExplicitDeny || dec.Allowed {
		return dec, nil
	}
	isOwner := req.OwnerID != uuid.Nil && req.OwnerID == req.SubjectID
	if isOwner && dec.Reason == "default_deny" {
		return policy.EvalDecision{
			Allowed: true,
			IsOwner: true,
			Reason:  "owner_default_allow",
		}, nil
	}
	return dec, nil
}

// EnrichTicket attaches compute-domain claims before Ed25519 ticket signing.
func (h *computeDomainHandler) EnrichTicket(_ context.Context, req policy.TicketRequest, decision policy.EvalDecision, claims map[string]any) error {
	claims["pep"] = "compute-runtime"
	claims["allowed_actions"] = append([]string(nil), req.Allow...)
	if len(req.Deny) > 0 {
		claims["denied_actions"] = append([]string(nil), req.Deny...)
	}
	claims["instance_access"] = decision.Allowed || req.IsOwner
	return nil
}
