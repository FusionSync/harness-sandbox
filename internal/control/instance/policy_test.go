package instance_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/instance"
	"github.com/harness-sandbox/harness-sandbox/internal/control/policy"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

func TestComputePolicyModuleAndProviderRegistryDecoupling(t *testing.T) {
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
	if err := instance.RegisterPolicy(eng); err != nil {
		t.Fatalf("RegisterPolicy: %v", err)
	}

	dc, ok := eng.Registry().Get(instance.PolicyDomain)
	if !ok {
		t.Fatal("expected compute domain registered")
	}
	actionMap := make(map[string]bool)
	for _, capDef := range dc.Capabilities {
		actionMap[capDef.Action] = true
	}
	for _, required := range []string{"*", "create", "start", "stop", "wake", "lifecycle", "proxy", "delete"} {
		if !actionMap[required] {
			t.Fatalf("expected compute action %q in capabilities: %+v", required, dc.Capabilities)
		}
	}

	adminID := store.NewUUIDv7()
	ownerID := store.NewUUIDv7()
	guestID := store.NewUUIDv7()
	instID := store.NewUUIDv7()

	// 1. ValidateRule rejects unknown action and wrong resource_type.
	_, err = eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceAdmin,
		Domain:       instance.PolicyDomain,
		SubjectType:  store.PolicySubjectUser,
		SubjectID:    guestID.String(),
		ResourceType: store.PolicyResourceInstance,
		ResourceID:   instID.String(),
		Action:       "route:terminal/*",
		Effect:       store.PolicyEffectAllow,
	})
	if !errors.Is(err, policy.ErrInvalidRule) {
		t.Fatalf("expected ErrInvalidRule for non-compute action, got %v", err)
	}
	_, err = eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceAdmin,
		Domain:       instance.PolicyDomain,
		SubjectType:  store.PolicySubjectUser,
		SubjectID:    guestID.String(),
		ResourceType: store.PolicyResourceNode,
		ResourceID:   instID.String(),
		Action:       instance.ActionProxy,
		Effect:       store.PolicyEffectAllow,
	})
	if !errors.Is(err, policy.ErrInvalidRule) {
		t.Fatalf("expected ErrInvalidRule when compute rule targets node, got %v", err)
	}

	// 2. Same-owner implicit allow vs non-owner default deny.
	ownerDec, err := eng.Evaluate(ctx, policy.EvalRequest{
		SubjectID:    ownerID,
		Domain:       instance.PolicyDomain,
		ResourceType: store.PolicyResourceInstance,
		ResourceID:   instID.String(),
		OwnerID:      ownerID,
		Action:       instance.ActionWake,
	})
	if err != nil || !ownerDec.Allowed || !ownerDec.IsOwner {
		t.Fatalf("expected same-owner implicit allow, got %+v err=%v", ownerDec, err)
	}
	guestDec, err := eng.Evaluate(ctx, policy.EvalRequest{
		SubjectID:    guestID,
		Domain:       instance.PolicyDomain,
		ResourceType: store.PolicyResourceInstance,
		ResourceID:   instID.String(),
		OwnerID:      ownerID,
		Action:       instance.ActionWake,
	})
	if err != nil || guestDec.Allowed {
		t.Fatalf("expected non-owner default deny, got %+v err=%v", guestDec, err)
	}

	// 3. Explicit Deny overrides owner.
	_, err = eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceAdmin,
		Domain:       instance.PolicyDomain,
		SubjectType:  store.PolicySubjectUser,
		SubjectID:    ownerID.String(),
		ResourceType: store.PolicyResourceInstance,
		ResourceID:   instID.String(),
		Action:       instance.ActionProxy,
		Effect:       store.PolicyEffectDeny,
		Extra:        map[string]any{"reason": "proxy_suspended"},
	})
	if err != nil {
		t.Fatalf("upsert compute deny: %v", err)
	}
	deniedDec, err := eng.Evaluate(ctx, policy.EvalRequest{
		SubjectID:    ownerID,
		Domain:       instance.PolicyDomain,
		ResourceType: store.PolicyResourceInstance,
		ResourceID:   instID.String(),
		OwnerID:      ownerID,
		Action:       instance.ActionProxy,
	})
	if err != nil || deniedDec.Allowed || deniedDec.Reason != "proxy_suspended" {
		t.Fatalf("expected explicit deny to override owner, got %+v err=%v", deniedDec, err)
	}

	// 4. EnrichTicket embeds compute claims.
	tok, _, err := eng.IssueTicket(ctx, ownerID, instID, ownerID, instance.PolicyDomain, "", 5*time.Minute)
	if err != nil {
		t.Fatalf("IssueTicket compute: %v", err)
	}
	claims, err := signer.Verify(tok)
	if err != nil {
		t.Fatalf("Verify compute ticket: %v", err)
	}
	if claims.DomainClaims["pep"] != "compute-runtime" {
		t.Fatalf("unexpected compute domain_claims: %+v", claims.DomainClaims)
	}

	// 5. Generic ProviderRegistry does NOT pre-register extension-owned sandbox_slot provider.
	reg := instance.NewProviderRegistry()
	if _, exists := reg.Get(store.ProviderSandboxSlot); exists {
		t.Fatal("core instance.NewProviderRegistry() must not pre-register extension provider sandbox_slot")
	}
	if _, exists := reg.Get(store.ProviderK8sContainer); !exists {
		t.Fatal("expected reserved k8s_container stub in ProviderRegistry")
	}
}
