package grant

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
)

type memGrantRepo struct {
	mu     sync.RWMutex
	grants map[string]Grant
}

func newMemGrantRepo() *memGrantRepo { return &memGrantRepo{grants: make(map[string]Grant)} }

func (m *memGrantRepo) Put(_ context.Context, g Grant) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.grants[g.ID] = g
	return nil
}
func (m *memGrantRepo) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.grants, id)
	return nil
}
func (m *memGrantRepo) ListByResource(_ context.Context, res ids.NodeKey) ([]Grant, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Grant
	for _, g := range m.grants {
		if g.Resource == res {
			out = append(out, g)
		}
	}
	return out, nil
}
func (m *memGrantRepo) ListByGrantee(_ context.Context, grantee ids.Owner) ([]Grant, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Grant
	for _, g := range m.grants {
		if g.Grantee == grantee {
			out = append(out, g)
		}
	}
	return out, nil
}
func (m *memGrantRepo) ListByOwner(_ context.Context, owner ids.Owner) ([]Grant, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Grant
	for _, g := range m.grants {
		if g.Resource.Owner == owner {
			out = append(out, g)
		}
	}
	return out, nil
}
func (m *memGrantRepo) ListAll(_ context.Context) ([]Grant, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Grant, 0, len(m.grants))
	for _, g := range m.grants {
		out = append(out, g)
	}
	return out, nil
}
func (m *memGrantRepo) GetByExternalRef(_ context.Context, tenant ids.TenantID, ref string) (Grant, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, g := range m.grants {
		if g.ExternalRef == ref && (g.CreatedBy.TenantID == tenant || g.Resource.Owner.TenantID == tenant || (g.Subject != nil && g.Subject.TenantID == tenant)) {
			return g, nil
		}
	}
	return Grant{}, ErrNotFound
}
func (m *memGrantRepo) DeleteByExternalRef(_ context.Context, tenant ids.TenantID, ref string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, g := range m.grants {
		if g.ExternalRef == ref && (g.CreatedBy.TenantID == tenant || g.Resource.Owner.TenantID == tenant || (g.Subject != nil && g.Subject.TenantID == tenant)) {
			delete(m.grants, id)
		}
	}
	return nil
}
func (m *memGrantRepo) DeleteByResource(_ context.Context, res ids.NodeKey) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for id, g := range m.grants {
		if g.Resource == res || (g.Selector != nil && g.Selector.NodeKey == res) {
			delete(m.grants, id)
			n++
		}
	}
	return n, nil
}

func TestGrantCreateTicketAndImmediateRevoke(t *testing.T) {
	fakeClk := clock.NewFake(time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC))
	signer, err := NewEd25519Signer(nil, nil, fakeClk)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(newMemGrantRepo(), signer, fakeClk)
	ctx := context.Background()

	owner := auth.Principal{TenantID: "t1", UserID: "alice", Roles: []string{auth.RoleUser}}
	guest := auth.Principal{TenantID: "t1", UserID: "bob", Roles: []string{auth.RoleUser}}
	nodeKey := ids.NodeKey{Owner: owner.Owner(), NodeID: "desk-alice"}

	// Before grant, bob is forbidden.
	if _, _, err := svc.IssueTicket(ctx, guest, nodeKey, "sess-1"); !errors.Is(err, auth.ErrForbidden) {
		t.Fatalf("expected ErrForbidden before grant, got %v", err)
	}

	// Ungranted admin/service MUST Fail-Closed (no silent fallback to RoleAppLocked).
	admin := auth.Principal{TenantID: "t1", UserID: "ops", Roles: []string{auth.RoleAdmin, auth.RoleService}}
	if _, _, err := svc.IssueTicket(ctx, admin, nodeKey, "sess-1"); !errors.Is(err, auth.ErrForbidden) {
		t.Fatalf("expected ungranted admin/service to fail closed with ErrForbidden, got %v", err)
	}

	// Alice grants guest access with allowedRoots and session scope.
	g, err := svc.Create(ctx, owner, Grant{
		Resource: nodeKey,
		Grantee:  guest.Owner(),
		Role:     RoleGuest,
		Scopes:   []string{"allowedRoots:/workspace/project", "sessions:sess-1", "allowTerminal:false"},
	})
	if err != nil {
		t.Fatalf("Create grant: %v", err)
	}

	// Bob can issue ticket for sess-1, and TicketClaims carries GrantID, DecisionID, AllowTerminal, Capabilities, Preset.
	tok, claims, err := svc.IssueTicket(ctx, guest, nodeKey, "sess-1")
	if err != nil {
		t.Fatalf("IssueTicket: %v", err)
	}
	if claims.Role != RoleGuest || claims.GrantID != g.ID || claims.DecisionID == "" ||
		claims.AllowTerminal || claims.Preset != PresetCollaborator || len(claims.Capabilities) == 0 ||
		len(claims.AllowedPaths) != 1 || claims.AllowedPaths[0] != "/workspace/project" {
		t.Fatalf("unexpected enriched TicketClaims: %+v", claims)
	}
	verified, err := signer.Verify(tok)
	if err != nil || verified.Subject != guest.Owner() || verified.GrantID != g.ID {
		t.Fatalf("Verify ticket failed: %+v err=%v", verified, err)
	}

	// Bob cannot issue ticket for disallowed session.
	if _, _, err := svc.IssueTicket(ctx, guest, nodeKey, "sess-other"); !errors.Is(err, auth.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for disallowed session, got %v", err)
	}

	// Alice revokes grant -> immediate denial for bob.
	if err := svc.Revoke(ctx, owner, g.ID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if _, _, err := svc.IssueTicket(ctx, guest, nodeKey, "sess-1"); !errors.Is(err, auth.ErrForbidden) {
		t.Fatalf("expected ErrForbidden after revoke, got %v", err)
	}
}

func TestStage5ProgressiveTiersDenyOverridesPresetsGroupsLabelsAndKillSwitch(t *testing.T) {
	fakeClk := clock.NewFake(time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC))
	signer, _ := NewEd25519Signer(nil, nil, fakeClk)
	svc := NewService(newMemGrantRepo(), signer, fakeClk)
	ctx := context.Background()

	admin := auth.Principal{TenantID: "acme", UserID: "admin", Roles: []string{auth.RoleAdmin}}
	alice := auth.Principal{TenantID: "acme", UserID: "alice", Roles: []string{auth.RoleUser}}
	resProd := ResourceDesc{
		NodeKey:      ids.NodeKey{Owner: alice.Owner(), NodeID: "gpu-01"},
		ExternalID:   "asset-gpu-01",
		Kind:         "byo_server",
		Labels:       map[string]string{"env": "prod", "team": "ml"},
		Capabilities: []string{"dsh.v2", "tcp", "custom.metrics"},
	}

	// 1. L0 Local: group + label selector with viewer preset -> monotonic non-amplification!
	// Even if caller requests terminal.exec and files.write on viewer preset, viewer ceiling strips them.
	if _, err := svc.Create(ctx, admin, Grant{
		Subject:      &SubjectRef{TenantID: "acme", Type: SubjectGroup, ID: "team-ml"},
		Selector:     &ResourceSelector{Labels: map[string]string{"env": "prod"}},
		Preset:       PresetViewer,
		Capabilities: []string{CapConnect, CapFilesRead, CapFilesWrite, CapTerminalExec},
		Protocols:    []string{"dsh.v2", "custom.*"},
		Source:       SourceLocal,
	}); err != nil {
		t.Fatalf("Create group+label binding: %v", err)
	}

	bobGroup := auth.Principal{
		TenantID: "acme",
		UserID:   "bob",
		Roles:    []string{auth.RoleUser},
		Groups:   []string{"team-ml"},
		IssuedAt: fakeClk.Now().UTC().Add(-time.Minute),
	}
	decRead, err := svc.Authorize(ctx, AuthzRequest{Principal: bobGroup, Resource: resProd, Capability: CapFilesRead, Protocol: "dsh.v2"})
	if err != nil || !decRead.Allowed || decRead.Preset != PresetViewer || decRead.AllowTerminal {
		t.Fatalf("expected viewer files.read allowed with allowTerminal=false, got %+v err=%v", decRead, err)
	}
	decWrite, _ := svc.Authorize(ctx, AuthzRequest{Principal: bobGroup, Resource: resProd, Capability: CapFilesWrite})
	if decWrite.Allowed {
		t.Fatalf("expected viewer monotonic ceiling to deny files.write, got %+v", decWrite)
	}
	decCustomProto, _ := svc.Authorize(ctx, AuthzRequest{Principal: bobGroup, Resource: resProd, Capability: CapConnect, Protocol: "custom.metrics"})
	if !decCustomProto.Allowed {
		t.Fatalf("expected custom.* wildcard protocol match to allow custom.metrics, got %+v", decCustomProto)
	}
	decDisallowedProto, _ := svc.Authorize(ctx, AuthzRequest{Principal: bobGroup, Resource: resProd, Capability: CapConnect, Protocol: "tcp"})
	if decDisallowedProto.Allowed {
		t.Fatalf("expected tcp protocol to be filtered out by binding protocols=[dsh.v2,custom.*], got %+v", decDisallowedProto)
	}

	// 2. L1 Zero-Callback JWT embedded peer_grants (grants collaborator on asset-gpu-01).
	carolJWT := auth.Principal{
		TenantID: "acme",
		UserID:   "carol",
		Roles:    []string{auth.RoleUser},
		TokenID:  "jti-carol-1",
		IssuedAt: fakeClk.Now().UTC().Add(-30 * time.Second),
		EmbeddedGrants: []auth.EmbeddedGrant{{
			ExternalID: "asset-gpu-01",
			Preset:     string(PresetCollaborator),
			Protocols:  []string{"dsh.v2"},
		}},
	}
	decJWT, _ := svc.Authorize(ctx, AuthzRequest{Principal: carolJWT, Resource: resProd, Capability: CapFilesWrite, Protocol: "dsh.v2"})
	if !decJWT.Allowed || decJWT.Source != SourceJWT || decJWT.Preset != PresetCollaborator || decJWT.AllowTerminal {
		t.Fatalf("expected L1 JWT collaborator files.write allow (no terminal), got %+v", decJWT)
	}
	decJWTTerm, _ := svc.Authorize(ctx, AuthzRequest{Principal: carolJWT, Resource: resProd, Capability: CapTerminalExec})
	if decJWTTerm.Allowed {
		t.Fatalf("expected collaborator preset to deny terminal.exec by default, got %+v", decJWTTerm)
	}

	// 3. L2 Push with ExternalRef idempotency & monotonic revision, PLUS Deny-Overrides over JWT!
	pushed, err := svc.Create(ctx, admin, Grant{
		Subject:     &SubjectRef{TenantID: "acme", Type: SubjectUser, ID: "carol"},
		Selector:    &ResourceSelector{ExternalID: "asset-gpu-01"},
		Effect:      EffectDeny,
		Source:      SourcePush,
		ExternalRef: "incident-lock-carol",
		Revision:    5,
	})
	if err != nil {
		t.Fatalf("Push deny binding: %v", err)
	}
	// Stale revision (3 < 5) must be rejected with ErrStaleRevision.
	if _, err := svc.Create(ctx, admin, Grant{
		Subject:     &SubjectRef{TenantID: "acme", Type: SubjectUser, ID: "carol"},
		Selector:    &ResourceSelector{ExternalID: "asset-gpu-01"},
		Effect:      EffectAllow,
		Source:      SourcePush,
		ExternalRef: "incident-lock-carol",
		Revision:    3,
	}); !errors.Is(err, ErrStaleRevision) {
		t.Fatalf("expected ErrStaleRevision for revision 3 < 5, got %v", err)
	}
	// Push Deny overrides Carol's unexpired L1 JWT Allow!
	decDenied, _ := svc.Authorize(ctx, AuthzRequest{Principal: carolJWT, Resource: resProd, Capability: CapFilesWrite})
	if decDenied.Allowed || decDenied.Source != SourcePush || decDenied.MatchedRule != pushed.ID {
		t.Fatalf("expected Push Deny to override JWT Allow, got %+v", decDenied)
	}

	// Delete Push Deny by ExternalRef -> Carol's JWT Allow works again.
	if err := svc.DeleteByExternalRef(ctx, admin, "incident-lock-carol"); err != nil {
		t.Fatalf("DeleteByExternalRef: %v", err)
	}
	decRestored, _ := svc.Authorize(ctx, AuthzRequest{Principal: carolJWT, Resource: resProd, Capability: CapFilesWrite})
	if !decRestored.Allowed {
		t.Fatalf("expected Carol JWT Allow restored after DeleteByExternalRef, got %+v", decRestored)
	}

	// 4. L2 Kill Switch (<2s revocation) overrides unexpired JWT immediately!
	svc.RevokePrincipal(carolJWT.Owner())
	decKilled, _ := svc.Authorize(ctx, AuthzRequest{Principal: carolJWT, Resource: resProd, Capability: CapConnect})
	if decKilled.Allowed || decKilled.Source != SourceRevocation {
		t.Fatalf("expected Kill Switch to override unexpired JWT, got %+v", decKilled)
	}
	// A fresh JWT issued strictly AFTER revocation cutoff succeeds (unless its JTI is denylisted).
	fakeClk.Advance(2 * time.Second)
	carolFresh := carolJWT
	carolFresh.TokenID = "jti-carol-2"
	carolFresh.IssuedAt = fakeClk.Now().UTC()
	decFresh, _ := svc.Authorize(ctx, AuthzRequest{Principal: carolFresh, Resource: resProd, Capability: CapConnect})
	if !decFresh.Allowed {
		t.Fatalf("expected fresh JWT issued after revocation cutoff to succeed, got %+v", decFresh)
	}
	svc.RevokeJTI("jti-carol-2", 10*time.Minute)
	decJTI, _ := svc.Authorize(ctx, AuthzRequest{Principal: carolFresh, Resource: resProd, Capability: CapConnect})
	if decJTI.Allowed || decJTI.Source != SourceRevocation {
		t.Fatalf("expected JTI denylist to revoke token immediately, got %+v", decJTI)
	}
}

func TestStage5L3PolicyWebhookHMACSingleflightSWRFailClosedAndSSRF(t *testing.T) {
	fakeClk := clock.NewFake(time.Date(2026, 12, 31, 11, 0, 0, 0, time.UTC))
	rev := secret.NewRevealer()
	secKey := []byte("super-secret-policy-webhook-key")

	// 1. SSRF protection blocks loopback/private/cloud-metadata by default!
	ssrfAuthz, err := NewPolicyWebhookAuthorizer(PolicyWebhookConfig{
		URL:      "http://169.254.169.254/latest/meta-data/",
		Secret:   rev.FromBytes(secKey),
		Revealer: rev,
		Clock:    fakeClk,
	})
	if err != nil {
		t.Fatalf("construct SSRF webhook authorizer: %v", err)
	}
	alice := auth.Principal{TenantID: "acme", UserID: "alice", Roles: []string{auth.RoleUser}}
	ownNode := ResourceDesc{NodeKey: ids.NodeKey{Owner: alice.Owner(), NodeID: "desk-alice"}}
	ssrfDec, err := ssrfAuthz.Authorize(context.Background(), AuthzRequest{Principal: alice, Resource: ownNode, Capability: CapConnect})
	if err != nil || ssrfDec.Allowed {
		t.Fatalf("expected SSRF metadata IP to be blocked fail-closed, got dec=%+v err=%v", ssrfDec, err)
	}

	// 2. Live webhook test (explicit AllowPrivateNetworks: true for httptest loopback):
	// Verify HMAC-SHA256 signature, singleflight coalescing, 60s self-own-device SWR grace,
	// and Fail-Closed on cross-user / new device / high-risk ops during outage!
	var mode atomic.Int32 // 0 = allow, 1 = 500 error, 2 = redirect (SSRF)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		ts := r.Header.Get(HeaderPolicyTimestamp)
		sig := r.Header.Get(HeaderPolicySignature)
		if !VerifyPolicyWebhookSignature(secKey, ts, sig, raw) {
			http.Error(w, "invalid signature", http.StatusUnauthorized)
			return
		}
		switch mode.Load() {
		case 1:
			http.Error(w, "upstream down", http.StatusInternalServerError)
			return
		case 2:
			http.Redirect(w, r, "http://169.254.169.254/", http.StatusFound)
			return
		}
		time.Sleep(40 * time.Millisecond) // allow concurrent callers to coalesce via singleflight
		_ = json.NewEncoder(w).Encode(map[string]any{
			"allowed":     true,
			"preset":      "collaborator",
			"matchedRule": "ticket-99",
		})
	}))
	defer srv.Close()

	wh, err := NewPolicyWebhookAuthorizer(PolicyWebhookConfig{
		URL:                  srv.URL,
		Secret:               rev.FromBytes(secKey),
		Revealer:             rev,
		Timeout:              1500 * time.Millisecond,
		SWRWindow:            60 * time.Second,
		AllowPrivateNetworks: true,
		Clock:                fakeClk,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Concurrent singleflight coalescing: 5 identical requests -> 1 upstream HTTP call!
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := wh.Authorize(context.Background(), AuthzRequest{Principal: alice, Resource: ownNode, Capability: CapConnect})
			if err != nil || !d.Allowed || d.MatchedRule != "ticket-99" {
				t.Errorf("concurrent webhook authorize failed: dec=%+v err=%v", d, err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("expected singleflight to coalesce 5 calls into 1, got %d", calls.Load())
	}

	// Simulate upstream outage (HTTP 500):
	mode.Store(1)
	// a) Previously verified self-to-own-device non-high-risk gets 60s SWR grace -> ALLOWED!
	fakeClk.Advance(30 * time.Second)
	swrDec, _ := wh.Authorize(context.Background(), AuthzRequest{Principal: alice, Resource: ownNode, Capability: CapConnect})
	if !swrDec.Allowed {
		t.Fatalf("expected 60s self-device SWR grace to allow, got %+v", swrDec)
	}
	// b) Cross-user share during outage MUST Fail-Closed!
	bob := auth.Principal{TenantID: "acme", UserID: "bob", Roles: []string{auth.RoleUser}}
	crossDec, _ := wh.Authorize(context.Background(), AuthzRequest{Principal: bob, Resource: ownNode, Capability: CapConnect})
	if crossDec.Allowed {
		t.Fatalf("expected cross-user access during outage to Fail-Closed, got %+v", crossDec)
	}
	// c) High-risk operation (settings.admin / terminal.exec) on own device during outage MUST Fail-Closed!
	highRiskDec, _ := wh.Authorize(context.Background(), AuthzRequest{Principal: alice, Resource: ownNode, Capability: CapSettingsAdmin})
	if highRiskDec.Allowed {
		t.Fatalf("expected high-risk settings.admin during outage to Fail-Closed, got %+v", highRiskDec)
	}
	// d) New uncached device during outage MUST Fail-Closed!
	newOwnNode := ResourceDesc{NodeKey: ids.NodeKey{Owner: alice.Owner(), NodeID: "desk-new"}}
	newDevDec, _ := wh.Authorize(context.Background(), AuthzRequest{Principal: alice, Resource: newOwnNode, Capability: CapConnect})
	if newDevDec.Allowed {
		t.Fatalf("expected uncached new device during outage to Fail-Closed, got %+v", newDevDec)
	}
	// e) After 60s SWR window expires, even cached own device MUST Fail-Closed!
	fakeClk.Advance(35 * time.Second)
	expiredSWR, _ := wh.Authorize(context.Background(), AuthzRequest{Principal: alice, Resource: ownNode, Capability: CapConnect})
	if expiredSWR.Allowed {
		t.Fatalf("expected expired SWR (>60s) to Fail-Closed, got %+v", expiredSWR)
	}

	// f) HTTP Redirect is blocked as SSRF!
	mode.Store(2)
	redirDec, _ := wh.Authorize(context.Background(), AuthzRequest{Principal: alice, Resource: ownNode, Capability: CapConnect})
	if redirDec.Allowed {
		t.Fatalf("expected HTTP redirect to be blocked by SSRF guard, got %+v", redirDec)
	}
}
