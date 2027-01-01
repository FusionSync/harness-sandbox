package dsh_test

import (
	"context"
	"errors"
	"testing"
	"time"
	"unicode"

	dshext "github.com/harness-sandbox/harness-sandbox/internal/control/extensions/dsh"
	ctli18n "github.com/harness-sandbox/harness-sandbox/internal/control/i18n"
	"github.com/harness-sandbox/harness-sandbox/internal/control/instance"
	"github.com/harness-sandbox/harness-sandbox/internal/control/policy"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

func hasNonASCII(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII {
			return true
		}
	}
	return false
}

func TestDSHExtensionRegistrationCallbacksI18nAndProvider(t *testing.T) {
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
	cat := ctli18n.NewCatalog()
	hosts := instance.NewHostRegistry(clk)
	providers := instance.NewProviderRegistry()

	// Before registering DSH extension: no dsh domain, no sandbox_slot provider, no dsh i18n keys.
	if eng.Registry().Has(dshext.PolicyDomain) {
		t.Fatal("dsh domain should not exist before dsh.Register")
	}
	if _, ok := providers.Get(store.ProviderSandboxSlot); ok {
		t.Fatal("sandbox_slot provider should not exist before dsh.Register")
	}
	if cat.NewLocalizer(ctli18n.LocaleEn).HasMessage("cap.domain.dsh.description") {
		t.Fatal("cap.domain.dsh.description should not exist before dsh.Register")
	}

	// Register the pluggable DSH extension.
	if err := dshext.Register(dshext.Options{
		Policy:    eng,
		Providers: providers,
		Hosts:     hosts,
		I18n:      cat,
	}); err != nil {
		t.Fatalf("dsh.Register: %v", err)
	}

	// Verify capabilities, provider, and localized en / zh-CN labels are registered.
	dc, ok := eng.Registry().Get(dshext.PolicyDomain)
	if !ok || len(dc.Capabilities) != 6 {
		t.Fatalf("expected 6 dsh capabilities, got ok=%v caps=%+v", ok, dc.Capabilities)
	}
	if _, ok := providers.Get(store.ProviderSandboxSlot); !ok {
		t.Fatal("expected sandbox_slot provider registered by dsh extension")
	}
	enLabel, enDesc := cat.NewLocalizer(ctli18n.LocaleEn).LocalizeCapability("dsh", "route:terminal/*", "", "")
	zhLabel, zhDesc := cat.NewLocalizer(ctli18n.LocaleZhCN).LocalizeCapability("dsh", "route:terminal/*", "", "")
	if enLabel != "Interactive Terminals" || enDesc == "" {
		t.Fatalf("unexpected en dsh label/desc: %q / %q", enLabel, enDesc)
	}
	if zhLabel == enLabel || !hasNonASCII(zhLabel) || !hasNonASCII(zhDesc) {
		t.Fatalf("expected localized zh-CN dsh label/desc, got %q / %q", zhLabel, zhDesc)
	}

	adminID := store.NewUUIDv7()
	ownerID := store.NewUUIDv7()
	guestID := store.NewUUIDv7()
	nodeID := store.NewUUIDv7()

	// 1. ValidateRule rejects non-route action and path traversal in conditions.
	_, err = eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceAdmin,
		Domain:       dshext.PolicyDomain,
		SubjectType:  store.PolicySubjectUser,
		SubjectID:    guestID.String(),
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		Action:       "arbitrary_invalid",
		Effect:       store.PolicyEffectAllow,
	})
	if !errors.Is(err, policy.ErrInvalidRule) {
		t.Fatalf("expected ErrInvalidRule for non-route dsh action, got %v", err)
	}
	_, err = eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceAdmin,
		Domain:       dshext.PolicyDomain,
		SubjectType:  store.PolicySubjectUser,
		SubjectID:    guestID.String(),
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		Action:       dshext.ActionSidebarFilesRead,
		Effect:       store.PolicyEffectAllow,
		Conditions:   map[string]any{"paths": []string{"/workspace/../etc"}},
	})
	if !errors.Is(err, policy.ErrInvalidRule) {
		t.Fatalf("expected ErrInvalidRule for path traversal in dsh conditions, got %v", err)
	}

	// 2. Same-owner implicit DSH route access.
	ownerDec, err := eng.Evaluate(ctx, policy.EvalRequest{
		SubjectID:    ownerID,
		Domain:       dshext.PolicyDomain,
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		OwnerID:      ownerID,
		Action:       dshext.ActionRouteTerminal,
	})
	if err != nil || !ownerDec.Allowed || !ownerDec.IsOwner {
		t.Fatalf("expected same-owner implicit DSH allow, got %+v err=%v", ownerDec, err)
	}

	// 3. Valid guest allow rule with path & readonly conditions + runtime context enforcement.
	_, err = eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceOwner,
		Domain:       dshext.PolicyDomain,
		SubjectType:  store.PolicySubjectUser,
		SubjectID:    guestID.String(),
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		Action:       dshext.ActionSidebarFilesRead,
		Effect:       store.PolicyEffectAllow,
		Conditions:   map[string]any{"paths": []string{"/workspace/docs"}, "readonly": true},
	})
	if err != nil {
		t.Fatalf("upsert valid dsh allow: %v", err)
	}
	okDec, err := eng.Evaluate(ctx, policy.EvalRequest{
		SubjectID:    guestID,
		Domain:       dshext.PolicyDomain,
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		OwnerID:      ownerID,
		Action:       dshext.ActionSidebarFilesRead,
		Context:      map[string]any{"path": "/workspace/docs/readme.md", "write": false},
	})
	if err != nil || !okDec.Allowed {
		t.Fatalf("expected allowed path inside /workspace/docs, got %+v err=%v", okDec, err)
	}
	outOfScopeDec, err := eng.Evaluate(ctx, policy.EvalRequest{
		SubjectID:    guestID,
		Domain:       dshext.PolicyDomain,
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		OwnerID:      ownerID,
		Action:       dshext.ActionSidebarFilesRead,
		Context:      map[string]any{"path": "/workspace/secrets/key.pem"},
	})
	if err != nil || outOfScopeDec.Allowed || outOfScopeDec.Reason != "path_out_of_scope" {
		t.Fatalf("expected path_out_of_scope denial, got %+v err=%v", outOfScopeDec, err)
	}
	roDec, err := eng.Evaluate(ctx, policy.EvalRequest{
		SubjectID:    guestID,
		Domain:       dshext.PolicyDomain,
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		OwnerID:      ownerID,
		Action:       dshext.ActionSidebarFilesRead,
		Context:      map[string]any{"path": "/workspace/docs/readme.md", "write": true},
	})
	if err != nil || roDec.Allowed || roDec.Reason != "readonly_violation" {
		t.Fatalf("expected readonly_violation denial, got %+v err=%v", roDec, err)
	}

	// 4. Explicit Deny overrides + EnrichTicket attaches DSH Gatekeeper PEP claims.
	_, err = eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceAdmin,
		Domain:       dshext.PolicyDomain,
		SubjectType:  store.PolicySubjectUser,
		SubjectID:    guestID.String(),
		ResourceType: store.PolicyResourceNode,
		ResourceID:   nodeID.String(),
		Action:       dshext.ActionRouteTerminal,
		Effect:       store.PolicyEffectDeny,
		Extra:        map[string]any{"reason": "terminal_blocked"},
	})
	if err != nil {
		t.Fatalf("upsert dsh deny: %v", err)
	}

	tok, _, err := eng.IssueTicket(ctx, guestID, nodeID, ownerID, dshext.PolicyDomain, "sess-42", 5*time.Minute)
	if err != nil {
		t.Fatalf("IssueTicket dsh: %v", err)
	}
	claims, err := signer.Verify(tok)
	if err != nil {
		t.Fatalf("Verify dsh ticket: %v", err)
	}
	if claims.DomainClaims["pep"] != "dsh-gatekeeper" || claims.DomainClaims["protocol"] != "harness.dsh.v2" {
		t.Fatalf("unexpected dsh domain_claims: %+v", claims.DomainClaims)
	}
	if claims.DomainClaims["role"] != "guest" || claims.DomainClaims["scope"] != "restricted" {
		t.Fatalf("unexpected guest role/scope in domain_claims: %+v", claims.DomainClaims)
	}
	routes, _ := claims.DomainClaims["allowed_routes"].([]any)
	if len(routes) != 1 || routes[0] != "sidebar/files/read" {
		t.Fatalf("expected allowed_routes=[sidebar/files/read], got %+v", claims.DomainClaims["allowed_routes"])
	}
}
