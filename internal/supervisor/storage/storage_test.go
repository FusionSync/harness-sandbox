package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	southboundv1 "github.com/FusionSync/fusion-control/pkg/southbound/v1"
)

func TestResolverAndTraversalPrevention(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	linkPath := filepath.Join(root, "escape-link")
	if err := os.Symlink(outside, linkPath); err != nil {
		t.Fatal(err)
	}

	r, err := NewResolver(root)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}

	plan, err := r.Resolve("sb1", southboundv1.Mount{
		Kind:   southboundv1.MountWorkspace,
		Source: "nfs://sandboxes/sb1/workspace",
	})
	if err != nil {
		t.Fatalf("Resolve valid: %v", err)
	}
	if plan.Target != DefaultWorkspaceTarget {
		t.Fatalf("Target = %q", plan.Target)
	}

	// Verify generic default mount profile maps southbound mount kinds to neutral paths.
	appHomePlan, err := r.Resolve("sb1", southboundv1.Mount{
		Kind:   southboundv1.MountAppHome,
		Source: "instances/sb1/app-home",
	})
	if err != nil || appHomePlan.Target != DefaultAppHomeTarget {
		t.Fatalf("Resolve MountAppHome: plan=%+v err=%v", appHomePlan, err)
	}
	// Verify per-slot custom MountProfile overrides targets dynamically.
	customPlan, err := r.ResolveWithProfile("sb1", southboundv1.Mount{
		Kind:   southboundv1.MountAppHome,
		Source: "instances/sb1/app-home",
	}, MountProfile{AppHomeTarget: "/home/sandbox/.custom"})
	if err != nil || customPlan.Target != "/home/sandbox/.custom" {
		t.Fatalf("ResolveWithProfile: plan=%+v err=%v", customPlan, err)
	}
	cachePlan, err := r.Resolve("sb1", southboundv1.Mount{
		Kind:   southboundv1.MountCache,
		Source: "instances/sb1/cache",
	})
	if err != nil || cachePlan.Target != DefaultCacheTarget {
		t.Fatalf("Resolve MountCache: plan=%+v err=%v", cachePlan, err)
	}
	if err := r.Prepare(context.Background(), []MountPlan{plan}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	info, err := os.Stat(plan.HostPath)
	if err != nil || !info.IsDir() {
		t.Fatalf("prepared dir missing: %v", err)
	}

	// Path traversal attempts.
	for _, bad := range []southboundv1.Mount{
		{Kind: southboundv1.MountWorkspace, Source: "nfs://../../etc/passwd"},
		{Kind: southboundv1.MountWorkspace, Source: filepath.Join(outside, "ws")},
		{Kind: southboundv1.MountWorkspace, Source: "escape-link/subdir"},
	} {
		if _, err := r.Resolve("sb1", bad); !errors.Is(err, ErrOutsideRoot) {
			t.Fatalf("expected ErrOutsideRoot for %+v, got %v", bad, err)
		}
	}

	// Forbidden /proc target.
	if _, err := r.Resolve("sb1", southboundv1.Mount{
		Kind:   southboundv1.MountShared,
		Source: "shared/foo",
		Target: "/proc/sys",
	}); !errors.Is(err, ErrInvalidTarget) {
		t.Fatalf("expected ErrInvalidTarget for /proc target, got %v", err)
	}
}

func TestDirLockerFencing(t *testing.T) {
	dir := t.TempDir()
	locker1 := NewDirLocker()
	locker2 := NewDirLocker()
	ctx := context.Background()

	lf17 := LockFile{SandboxID: "sb1", Holder: "pod-a", Epoch: 17, Generation: 1, AcquiredAt: time.Now()}
	if err := locker1.Acquire(ctx, dir, lf17); err != nil {
		t.Fatalf("Acquire epoch 17: %v", err)
	}

	// Another locker cannot acquire while flock is held.
	if err := locker2.Acquire(ctx, dir, LockFile{SandboxID: "sb1", Holder: "pod-b", Epoch: 18}); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("expected ErrLockHeld, got %v", err)
	}
	// Stale epoch gets ErrStaleEpoch even while held.
	if err := locker2.Acquire(ctx, dir, LockFile{SandboxID: "sb1", Holder: "pod-b", Epoch: 16}); !errors.Is(err, ErrStaleEpoch) {
		t.Fatalf("expected ErrStaleEpoch, got %v", err)
	}

	// Release preserves epoch fencing on disk.
	if err := locker1.Release(ctx, dir, lf17); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if err := locker2.Acquire(ctx, dir, LockFile{SandboxID: "sb1", Holder: "pod-b", Epoch: 16}); !errors.Is(err, ErrStaleEpoch) {
		t.Fatalf("expected ErrStaleEpoch after release, got %v", err)
	}
	if err := locker2.Acquire(ctx, dir, LockFile{SandboxID: "sb1", Holder: "pod-b", Epoch: 18}); err != nil {
		t.Fatalf("Acquire epoch 18 after release: %v", err)
	}
	defer locker2.Release(ctx, dir, LockFile{Epoch: 18})

	got, ok, err := locker2.Read(ctx, dir)
	if err != nil || !ok || got.Epoch != 18 || got.Holder != "pod-b" {
		t.Fatalf("Read = (%+v, %v, %v)", got, ok, err)
	}
}
