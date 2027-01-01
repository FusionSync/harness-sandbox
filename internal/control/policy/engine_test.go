package policy_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/policy"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

func strPtr(s string) *string { return &s }

func newTestEngine(t *testing.T) *policy.Engine {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.DBConfig{Driver: store.DriverSQLite, DSN: ":memory:", QuietLog: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	clk := clock.Real()
	signer, err := policy.NewTicketSigner(nil, nil, clk)
	if err != nil {
		t.Fatal(err)
	}
	return policy.NewEngine(db.GORM, policy.NewRegistry(), signer, clk)
}

func TestRegistryStartsEmptyAndDomainAgnostic(t *testing.T) {
	reg := policy.NewRegistry()
	if got := reg.List(); len(got) != 0 {
		t.Fatalf("expected NewRegistry() to start empty, got %d domains: %+v", len(got), got)
	}
	for _, domain := range []string{"mesh", "compute", "dsh"} {
		if reg.Has(domain) {
			t.Fatalf("pure policy.NewRegistry() must not pre-register domain %q", domain)
		}
	}
}

func TestIssueTicketRequiresExplicitDomain(t *testing.T) {
	ctx := context.Background()
	eng := newTestEngine(t)

	ownerID := store.NewUUIDv7()
	nodeID := store.NewUUIDv7()

	for _, bad := range []string{"", "   ", "*"} {
		_, _, err := eng.IssueTicket(ctx, ownerID, nodeID, ownerID, bad, "", 5*time.Minute)
		if !errors.Is(err, policy.ErrDomainRequired) {
			t.Fatalf("IssueTicket(domain=%q): expected ErrDomainRequired, got %v", bad, err)
		}
	}
}

type strictNotebookHandler struct {
	policy.BaseDomainHandler
	requireExplicitOwnerGrant bool
}

func (h *strictNotebookHandler) ValidateRule(_ context.Context, rule *store.PolicyRule) error {
	if rule.Action != "*" && !strings.HasPrefix(rule.Action, "cell:") {
		return errors.New("notebook actions must be '*' or start with 'cell:'")
	}
	return nil
}

func (h *strictNotebookHandler) Evaluate(ctx context.Context, req policy.EvalRequest, next policy.EvalFunc) (policy.EvalDecision, error) {
	dec, err := next(ctx, req)
	if err != nil || dec.ExplicitDeny {
		return dec, err
	}
	if !dec.Allowed && dec.IsOwner && dec.Reason == "default_deny" && !h.requireExplicitOwnerGrant {
		return policy.EvalDecision{Allowed: true, IsOwner: true, Reason: "notebook_owner_allow"}, nil
	}
	return dec, nil
}

func (h *strictNotebookHandler) EnrichTicket(_ context.Context, req policy.TicketRequest, _ policy.EvalDecision, claims map[string]any) error {
	claims["pep"] = "notebook-runtime"
	claims["cell_scopes"] = req.Allow
	return nil
}

func TestDomainHandlerCallbacksAndDynamicFallback(t *testing.T) {
	ctx := context.Background()
	eng := newTestEngine(t)

	handler := &strictNotebookHandler{}
	err := eng.RegisterModule(policy.DomainCapabilities{
		Domain:      "notebook",
		Description: "Notebook runtime permissions",
		Capabilities: []policy.CapabilityDefinition{
			{Action: "*", Label: "All Cells"},
			{Action: "cell:read", Label: "Read Cells"},
			{Action: "cell:exec", Label: "Execute Cells"},
		},
	}, handler)
	if err != nil {
		t.Fatalf("RegisterModule: %v", err)
	}

	adminID := store.NewUUIDv7()
	ownerID := store.NewUUIDv7()
	guestID := store.NewUUIDv7()
	nodeID := store.NewUUIDv7()

	// 1. ValidateRule rejects invalid action for notebook domain.
	_, err = eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceAdmin,
		Domain:       "notebook",
		SubjectType:  store.PolicySubjectUser,
		SubjectID:    guestID.String(),
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		Action:       "invalid_action",
		Effect:       store.PolicyEffectAllow,
	})
	if !errors.Is(err, policy.ErrInvalidRule) {
		t.Fatalf("expected ErrInvalidRule from ValidateRule, got %v", err)
	}

	// 2. Valid rule accepted; owner default allow works through DomainHandler.Evaluate.
	_, err = eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceAdmin,
		Domain:       "notebook",
		SubjectType:  store.PolicySubjectUser,
		SubjectID:    guestID.String(),
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		Action:       "cell:read",
		Effect:       store.PolicyEffectAllow,
	})
	if err != nil {
		t.Fatalf("upsert valid notebook rule: %v", err)
	}

	ownerDec, err := eng.Evaluate(ctx, policy.EvalRequest{
		SubjectID:    ownerID,
		Domain:       "notebook",
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		OwnerID:      ownerID,
		Action:       "cell:exec",
	})
	if err != nil || !ownerDec.Allowed || ownerDec.Reason != "notebook_owner_allow" {
		t.Fatalf("unexpected owner decision: %+v err=%v", ownerDec, err)
	}

	// 3. Explicit Deny overrides even owner!
	_, err = eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceAdmin,
		Domain:       "notebook",
		SubjectType:  store.PolicySubjectAny,
		SubjectID:    "*",
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		Action:       "cell:exec",
		Effect:       store.PolicyEffectDeny,
		Extra:        map[string]any{"reason": "exec_frozen"},
	})
	if err != nil {
		t.Fatalf("upsert deny rule: %v", err)
	}
	deniedOwner, err := eng.Evaluate(ctx, policy.EvalRequest{
		SubjectID:    ownerID,
		Domain:       "notebook",
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		OwnerID:      ownerID,
		Action:       "cell:exec",
	})
	if err != nil || deniedOwner.Allowed || deniedOwner.Reason != "exec_frozen" {
		t.Fatalf("expected explicit deny to override owner, got %+v err=%v", deniedOwner, err)
	}

	// 4. EnrichTicket embeds custom DomainClaims into the signed Ed25519 JWT.
	tok, claims, err := eng.IssueTicket(ctx, guestID, nodeID, ownerID, "notebook", "sess-1", 5*time.Minute)
	if err != nil {
		t.Fatalf("IssueTicket: %v", err)
	}
	verified, err := eng.Signer().Verify(tok)
	if err != nil {
		t.Fatalf("Verify ticket: %v", err)
	}
	if verified.Domain != "notebook" || verified.DomainClaims["pep"] != "notebook-runtime" {
		t.Fatalf("expected enriched domain_claims in verified JWT, got %+v (issued=%+v)", verified.DomainClaims, claims.DomainClaims)
	}

	// 5. Dynamic external domain with NO Go DomainHandler uses generic base evaluator + wildcard matching.
	if err := eng.RegisterCapability(policy.DomainCapabilities{
		Domain:      "ext_plugin",
		Description: "External runtime plugin",
		Capabilities: []policy.CapabilityDefinition{
			{Action: "item:*", Label: "All Item Actions"},
			{Action: "item:view", Label: "View Item"},
		},
	}); err != nil {
		t.Fatalf("RegisterCapability: %v", err)
	}
	// Idempotent re-register succeeds.
	if err := eng.RegisterCapability(policy.DomainCapabilities{
		Domain:      "ext_plugin",
		Description: "External runtime plugin",
		Capabilities: []policy.CapabilityDefinition{
			{Action: "item:view", Label: "View Item"},
		},
	}); err != nil {
		t.Fatalf("idempotent RegisterCapability failed: %v", err)
	}
	_, err = eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceAdmin,
		Domain:       "ext_plugin",
		SubjectType:  store.PolicySubjectUser,
		SubjectID:    guestID.String(),
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		Action:       "item:*",
		Effect:       store.PolicyEffectAllow,
	})
	if err != nil {
		t.Fatalf("upsert external plugin rule: %v", err)
	}
	extDec, err := eng.Evaluate(ctx, policy.EvalRequest{
		SubjectID:    guestID,
		Domain:       "ext_plugin",
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		OwnerID:      ownerID,
		Action:       "item:view",
	})
	if err != nil || !extDec.Allowed {
		t.Fatalf("expected wildcard match on dynamic external domain, got %+v err=%v", extDec, err)
	}
	if _, _, err := eng.IssueTicket(ctx, guestID, nodeID, ownerID, "ext_plugin", "", 5*time.Minute); err != nil {
		t.Fatalf("IssueTicket on dynamic external domain failed: %v", err)
	}
}

func TestEngineUpdatePolicyGuardsAndConflict(t *testing.T) {
	ctx := context.Background()
	eng := newTestEngine(t)

	adminID := store.NewUUIDv7()
	ownerID := store.NewUUIDv7()
	targetUserID := store.NewUUIDv7()
	nodeID := store.NewUUIDv7()

	exp := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)

	adminRule, err := eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceAdmin,
		Domain:       "alpha",
		SubjectType:  store.PolicySubjectUser,
		SubjectID:    targetUserID.String(),
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		Action:       "connect",
		Effect:       store.PolicyEffectAllow,
		ExpiresAt:    &exp,
		Extra:        map[string]any{"reason": "initial"},
	})
	if err != nil {
		t.Fatalf("upsert admin rule: %v", err)
	}

	// Owner cannot edit admin rule (source priority guard)
	_, err = eng.Update(ctx, ownerID, store.PolicySourceOwner, adminRule.ID, policy.UpdateInput{
		Effect: strPtr(store.PolicyEffectDeny),
	})
	if !errors.Is(err, policy.ErrSourcePriorityError) {
		t.Fatalf("expected ErrSourcePriorityError when owner edits admin rule, got %v", err)
	}

	// Admin updates action, effect, conditions, extra, and clears expires_at
	updated, err := eng.Update(ctx, adminID, store.PolicySourceAdmin, adminRule.ID, policy.UpdateInput{
		Domain:        strPtr("beta"),
		Action:        strPtr("route:files/read"),
		Effect:        strPtr(store.PolicyEffectDeny),
		Conditions:    map[string]any{"paths": []string{"/workspace/docs"}, "readonly": true},
		SetConditions: true,
		ExpiresAt:     nil,
		SetExpiresAt:  true,
		Extra:         map[string]any{"reason": "audit_lockdown"},
		SetExtra:      true,
	})
	if err != nil {
		t.Fatalf("update admin rule: %v", err)
	}
	if updated.Domain != "beta" || updated.Action != "route:files/read" || updated.Effect != store.PolicyEffectDeny {
		t.Fatalf("unexpected updated fields: %+v", updated)
	}
	if updated.ExpiresAt != nil {
		t.Fatalf("expected expires_at cleared to nil, got %v", updated.ExpiresAt)
	}
	if updated.ExtraMap()["reason"] != "audit_lockdown" {
		t.Fatalf("expected extra.reason=audit_lockdown, got %v", updated.ExtraMap())
	}

	// Create a second rule, then attempt to edit the second rule to collide with the first
	secondRule, err := eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceAdmin,
		Domain:       "beta",
		SubjectType:  store.PolicySubjectUser,
		SubjectID:    targetUserID.String(),
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		Action:       "route:terminal/*",
		Effect:       store.PolicyEffectAllow,
	})
	if err != nil {
		t.Fatalf("upsert second rule: %v", err)
	}

	_, err = eng.Update(ctx, adminID, store.PolicySourceAdmin, secondRule.ID, policy.UpdateInput{
		Action: strPtr("route:files/read"),
	})
	if !errors.Is(err, policy.ErrRuleConflict) {
		t.Fatalf("expected ErrRuleConflict on 7-column key collision, got %v", err)
	}

	// Owner rule cannot be escalated to external/admin by owner
	ownerRule, err := eng.Upsert(ctx, ownerID, store.PolicySourceOwner, policy.UpsertInput{
		Source:       store.PolicySourceOwner,
		Domain:       "alpha",
		SubjectType:  store.PolicySubjectUser,
		SubjectID:    targetUserID.String(),
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		Action:       "connect",
		Effect:       store.PolicyEffectAllow,
	})
	if err != nil {
		t.Fatalf("upsert owner rule: %v", err)
	}
	_, err = eng.Update(ctx, ownerID, store.PolicySourceOwner, ownerRule.ID, policy.UpdateInput{
		Source: strPtr(store.PolicySourceAdmin),
	})
	if !errors.Is(err, policy.ErrSourcePriorityError) {
		t.Fatalf("expected ErrSourcePriorityError on source escalation, got %v", err)
	}
}
