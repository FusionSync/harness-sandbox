package mesh_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/policy"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

func TestMeshPolicyModuleRegistrationAndCallbacks(t *testing.T) {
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
	svc := mesh.NewService(db.GORM, nil, eng, nil, clk)

	if err := svc.RegisterPolicy(eng); err != nil {
		t.Fatalf("RegisterPolicy: %v", err)
	}

	dc, ok := eng.Registry().Get(mesh.PolicyDomain)
	if !ok || len(dc.Capabilities) != 4 {
		t.Fatalf("expected 4 mesh capabilities, got ok=%v caps=%+v", ok, dc.Capabilities)
	}

	adminID := store.NewUUIDv7()
	ownerID := store.NewUUIDv7()
	peerID := store.NewUUIDv7()

	// Create a real active node so meshDomainHandler can verify node status.
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	dn, _, _ := mesh.DeriveDeviceNetID(pub)
	node := store.Node{
		DeviceNetID: dn,
		PublicKey:   pub,
		OwnerID:     ownerID,
		DisplayName: "Mesh Node",
		Status:      store.NodeStatusActive,
	}
	if err := db.GORM.Create(&node).Error; err != nil {
		t.Fatalf("create node: %v", err)
	}

	// 1. ValidateRule rejects unsupported mesh action.
	_, err = eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceAdmin,
		Domain:       mesh.PolicyDomain,
		SubjectType:  store.PolicySubjectUser,
		SubjectID:    peerID.String(),
		ResourceType: store.PolicyResourceNode,
		ResourceID:   node.ID.String(),
		Action:       "bogus_action",
		Effect:       store.PolicyEffectAllow,
	})
	if !errors.Is(err, policy.ErrInvalidRule) {
		t.Fatalf("expected ErrInvalidRule for bogus mesh action, got %v", err)
	}

	// 2. ValidateRule rejects targeting instance resource_type in mesh domain.
	_, err = eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceAdmin,
		Domain:       mesh.PolicyDomain,
		SubjectType:  store.PolicySubjectUser,
		SubjectID:    peerID.String(),
		ResourceType: store.PolicyResourceInstance,
		ResourceID:   node.ID.String(),
		Action:       mesh.ActionConnect,
		Effect:       store.PolicyEffectAllow,
	})
	if !errors.Is(err, policy.ErrInvalidRule) {
		t.Fatalf("expected ErrInvalidRule when mesh rule targets instance, got %v", err)
	}

	// 3. Same-owner implicit allow handled cleanly inside meshDomainHandler.
	ownerDec, err := eng.Evaluate(ctx, policy.EvalRequest{
		SubjectID:    ownerID,
		Domain:       mesh.PolicyDomain,
		ResourceType: store.PolicyResourceNode,
		ResourceID:   node.ID.String(),
		OwnerID:      ownerID,
		Action:       mesh.ActionConnect,
	})
	if err != nil || !ownerDec.Allowed || !ownerDec.IsOwner {
		t.Fatalf("expected same-owner implicit allow, got %+v err=%v", ownerDec, err)
	}

	// 4. Non-owner defaults to deny until explicitly allowed.
	peerDec, err := eng.Evaluate(ctx, policy.EvalRequest{
		SubjectID:    peerID,
		Domain:       mesh.PolicyDomain,
		ResourceType: store.PolicyResourceNode,
		ResourceID:   node.ID.String(),
		OwnerID:      ownerID,
		Action:       mesh.ActionConnect,
	})
	if err != nil || peerDec.Allowed {
		t.Fatalf("expected non-owner default deny, got %+v err=%v", peerDec, err)
	}

	// 5. EnrichTicket embeds mesh claims into signed JWT.
	tok, _, err := eng.IssueTicket(ctx, ownerID, node.ID, ownerID, mesh.PolicyDomain, "", 5*time.Minute)
	if err != nil {
		t.Fatalf("IssueTicket: %v", err)
	}
	claims, err := signer.Verify(tok)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if claims.DomainClaims["pep"] != "devicenet-mesh" || claims.DomainClaims["peer_access"] != true {
		t.Fatalf("unexpected mesh domain_claims: %+v", claims.DomainClaims)
	}

	// 6. Explicit admin Deny overrides even owner!
	_, err = eng.Upsert(ctx, adminID, store.PolicySourceAdmin, policy.UpsertInput{
		Source:       store.PolicySourceAdmin,
		Domain:       mesh.PolicyDomain,
		SubjectType:  store.PolicySubjectUser,
		SubjectID:    ownerID.String(),
		ResourceType: store.PolicyResourceNode,
		ResourceID:   node.ID.String(),
		Action:       mesh.ActionRelay,
		Effect:       store.PolicyEffectDeny,
		Extra:        map[string]any{"reason": "relay_disabled"},
	})
	if err != nil {
		t.Fatalf("upsert deny rule: %v", err)
	}
	deniedDec, err := eng.Evaluate(ctx, policy.EvalRequest{
		SubjectID:    ownerID,
		Domain:       mesh.PolicyDomain,
		ResourceType: store.PolicyResourceNode,
		ResourceID:   node.ID.String(),
		OwnerID:      ownerID,
		Action:       mesh.ActionRelay,
	})
	if err != nil || deniedDec.Allowed || deniedDec.Reason != "relay_disabled" {
		t.Fatalf("expected admin deny to override owner, got %+v err=%v", deniedDec, err)
	}

	// 7. Archiving the node blocks mesh evaluation even for the owner.
	if _, err := svc.ArchiveNode(ctx, ownerID, false, node.ID); err != nil {
		t.Fatalf("ArchiveNode: %v", err)
	}
	archDec, err := eng.Evaluate(ctx, policy.EvalRequest{
		SubjectID:    ownerID,
		Domain:       mesh.PolicyDomain,
		ResourceType: store.PolicyResourceNode,
		ResourceID:   node.ID.String(),
		OwnerID:      ownerID,
		Action:       mesh.ActionConnect,
	})
	if err != nil || archDec.Allowed || archDec.Reason != "node_archived" {
		t.Fatalf("expected archived node denial, got %+v err=%v", archDec, err)
	}
}
