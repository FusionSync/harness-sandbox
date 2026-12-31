package memory

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/grant"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/scheduler"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

func TestStoreSnapshotRoundTrip(t *testing.T) {
	snapPath := filepath.Join(t.TempDir(), "state.json")
	st, err := NewStore(WithSnapshotFile(snapPath))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	owner := ids.Owner{TenantID: "t1", UserID: "u1"}
	nodeKey := ids.NodeKey{Owner: owner, NodeID: "node-1"}
	if err := st.Put(ctx, mesh.Node{Key: nodeKey, Kind: mesh.KindDesktop, DisplayName: "Dev Box", Presence: mesh.PresenceOnline}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantRepositoryAdapter().Put(ctx, grant.Grant{
		ID:       "grt-1",
		Resource: nodeKey,
		Grantee:  ids.Owner{TenantID: "t1", UserID: "u2"},
		Role:     grant.RoleGuest,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutIntent(ctx, scheduler.Intent{
		SandboxID: "sb-1",
		Owner:     owner,
		Mode:      supervisorv1.ModeCloudHost,
		Desired:   scheduler.DesiredActive,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.LeaseStoreAdapter().Acquire(ctx, "sandbox:sb-1", "pod-1", time.Minute); err != nil {
		t.Fatal(err)
	}

	// Reload from disk into a fresh Store instance.
	st2, err := NewStore(WithSnapshotFile(snapPath))
	if err != nil {
		t.Fatal(err)
	}
	n, err := st2.Get(ctx, nodeKey)
	if err != nil || n.DisplayName != "Dev Box" {
		t.Fatalf("reloaded node mismatch: %+v err=%v", n, err)
	}
	in, err := st2.GetIntent(ctx, "sb-1")
	if err != nil || in.Generation != 1 {
		t.Fatalf("reloaded intent mismatch: %+v err=%v", in, err)
	}
	// Next lease acquisition must keep monotonic epoch > 1.
	l2, err := st2.LeaseStoreAdapter().Preempt(ctx, "sandbox:sb-1", "pod-2", time.Minute)
	if err != nil || l2.Epoch != 2 {
		t.Fatalf("expected epoch 2 after snapshot reload, got %+v err=%v", l2, err)
	}
}
