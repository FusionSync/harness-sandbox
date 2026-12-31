package policy_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/policy"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

func strPtr(s string) *string { return &s }

func TestEngineUpdatePolicyGuardsAndConflict(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, store.DBConfig{Driver: store.DriverSQLite, DSN: ":memory:", QuietLog: true})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	clk := clock.Real()
	signer, err := policy.NewTicketSigner(nil, nil, clk)
	if err != nil {
		t.Fatal(err)
	}
	eng := policy.NewEngine(db.GORM, policy.NewRegistry(), signer, clk)

	adminID := store.NewUUIDv7()
	ownerID := store.NewUUIDv7()
	targetUserID := store.NewUUIDv7()
	nodeID := store.NewUUIDv7()

	exp := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)

	adminRule, err := eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceAdmin,
		Domain:       "mesh",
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
		Domain:        strPtr("dsh"),
		Action:        strPtr("route:sidebar/files/read"),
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
	if updated.Domain != "dsh" || updated.Action != "route:sidebar/files/read" || updated.Effect != store.PolicyEffectDeny {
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
		Domain:       "dsh",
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
		Action: strPtr("route:sidebar/files/read"),
	})
	if !errors.Is(err, policy.ErrRuleConflict) {
		t.Fatalf("expected ErrRuleConflict on 7-column key collision, got %v", err)
	}

	// Owner rule cannot be escalated to external/admin by owner
	ownerRule, err := eng.Upsert(ctx, ownerID, store.PolicySourceOwner, policy.UpsertInput{
		Source:       store.PolicySourceOwner,
		Domain:       "mesh",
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
