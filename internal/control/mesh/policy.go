package mesh

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/harness-sandbox/harness-sandbox/internal/control/policy"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
)

// PolicyDomain is the capability domain owned by the mesh networking module.
const (
	PolicyDomain = "mesh"

	ActionAll     = "*"
	ActionConnect = "connect"
	ActionSignal  = "signal"
	ActionRelay   = "relay"
)

var validMeshActions = map[string]bool{
	ActionAll:     true,
	ActionConnect: true,
	ActionSignal:  true,
	ActionRelay:   true,
}

// PolicyCapabilities returns the capability catalog owned by internal/control/mesh.
func PolicyCapabilities() policy.DomainCapabilities {
	return policy.DomainCapabilities{
		Domain:      PolicyDomain,
		Description: "DeviceNet peer-to-peer and relayed mesh networking",
		Capabilities: []policy.CapabilityDefinition{
			{Action: ActionAll, Label: "All Mesh Actions", Description: "All mesh networking actions"},
			{Action: ActionConnect, Label: "Connect Peer", Description: "Establish DeviceNet connection and signal peer"},
			{Action: ActionSignal, Label: "Exchange Signals", Description: "Exchange signaling envelopes with peer"},
			{Action: ActionRelay, Label: "Relay Traffic", Description: "Use circuit relay or TURN toward peer"},
		},
	}
}

// RegisterPolicy registers the "mesh" capability catalog and meshDomainHandler callbacks
// into the domain-agnostic policy.Engine.
func RegisterPolicy(engine *policy.Engine, svc *Service) error {
	if engine == nil {
		return nil
	}
	return engine.RegisterModule(PolicyCapabilities(), NewDomainHandler(svc))
}

// RegisterPolicy registers this mesh Service's capability catalog and DomainHandler into engine.
func (s *Service) RegisterPolicy(engine *policy.Engine) error {
	return RegisterPolicy(engine, s)
}

type meshDomainHandler struct {
	policy.BaseDomainHandler
	svc *Service
}

// NewDomainHandler constructs the mesh module's policy.DomainHandler.
// When svc is non-nil, Evaluate also verifies that existing target nodes are not archived.
func NewDomainHandler(svc *Service) policy.DomainHandler {
	return &meshDomainHandler{svc: svc}
}

// ValidateRule enforces valid mesh actions and resource types on policy rules in the "mesh" domain.
func (h *meshDomainHandler) ValidateRule(_ context.Context, rule *store.PolicyRule) error {
	act := strings.TrimSpace(rule.Action)
	if !validMeshActions[act] {
		return fmt.Errorf("%w: unsupported mesh action %q (allowed: *, connect, signal, relay)", policy.ErrInvalidRule, act)
	}
	if rule.ResourceType != store.PolicyResourceNode && rule.ResourceType != store.PolicyResourceAny {
		return fmt.Errorf("%w: mesh policy rules must target resource_type 'node' or '*'", policy.ErrInvalidRule)
	}
	return nil
}

// Evaluate delegates standard priority ACL (admin > external > owner, Deny-Overrides,
// expiration) to next(ctx, req), verifies node archival state when applicable, and handles
// same-owner implicit mesh peering inside the mesh module.
func (h *meshDomainHandler) Evaluate(ctx context.Context, req policy.EvalRequest, next policy.EvalFunc) (policy.EvalDecision, error) {
	isOwner := req.OwnerID != uuid.Nil && req.OwnerID == req.SubjectID

	if h.svc != nil && h.svc.db != nil && req.ResourceType == store.PolicyResourceNode && req.ResourceID != "*" {
		if nodeID, err := uuid.Parse(strings.TrimSpace(req.ResourceID)); err == nil {
			var node store.Node
			if ferr := h.svc.db.WithContext(ctx).Select("id", "status").First(&node, "id = ?", nodeID).Error; ferr == nil {
				if node.Status == store.NodeStatusArchived {
					return policy.EvalDecision{
						Allowed:      false,
						IsOwner:      isOwner,
						Reason:       "node_archived",
						ExplicitDeny: true,
					}, nil
				}
			}
		}
	}

	dec, err := next(ctx, req)
	if err != nil {
		return policy.EvalDecision{}, err
	}
	if dec.ExplicitDeny || dec.Allowed {
		return dec, nil
	}
	// Same-owner implicit mesh peering allow when no explicit Deny matched.
	if isOwner && dec.Reason == "default_deny" {
		return policy.EvalDecision{
			Allowed: true,
			IsOwner: true,
			Reason:  "owner_default_allow",
		}, nil
	}
	return dec, nil
}

// EnrichTicket attaches mesh-domain claims before Ed25519 ticket signing.
func (h *meshDomainHandler) EnrichTicket(_ context.Context, req policy.TicketRequest, decision policy.EvalDecision, claims map[string]any) error {
	claims["pep"] = "devicenet-mesh"
	claims["allowed_actions"] = append([]string(nil), req.Allow...)
	if len(req.Deny) > 0 {
		claims["denied_actions"] = append([]string(nil), req.Deny...)
	}
	claims["peer_access"] = decision.Allowed || req.IsOwner
	return nil
}
