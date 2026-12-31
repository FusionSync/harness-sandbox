package grant

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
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

	// Bob can issue ticket for sess-1, and signature verifies.
	tok, claims, err := svc.IssueTicket(ctx, guest, nodeKey, "sess-1")
	if err != nil {
		t.Fatalf("IssueTicket: %v", err)
	}
	if claims.Role != RoleGuest || len(claims.AllowedPaths) != 1 || claims.AllowedPaths[0] != "/workspace/project" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	verified, err := signer.Verify(tok)
	if err != nil || verified.Subject != guest.Owner() {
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
