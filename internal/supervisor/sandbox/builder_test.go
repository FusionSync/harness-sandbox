package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	southboundv1 "github.com/FusionSync/harness-control/pkg/southbound/v1"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/config"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/storage"
)

func TestBuildOuterGolden(t *testing.T) {
	b := NewBuilder(config.Defaults().Paths)
	spec := OuterSpec{
		Slot:           3,
		Mode:           southboundv1.ModeAutonomousAgent,
		Network:        southboundv1.NetworkIsolated,
		HostSlotRunDir: "/run/harness/slots/3",
		Mounts: []storage.MountPlan{
			{Kind: southboundv1.MountAppHome, HostPath: "/var/lib/harness/storage/sb1/dsh-home", Target: SandboxDSHHome},
			{Kind: southboundv1.MountWorkspace, HostPath: "/var/lib/harness/storage/sb1/workspace", Target: SandboxWorkspace},
			{Kind: southboundv1.MountShared, HostPath: "/var/lib/harness/storage/shared/t1", Target: "/home/sandbox/clouddrive", ReadOnly: true},
		},
		TmpBytes: 268435456,
		HeapMiB:  768,
		Env:      map[string]string{"TZ": "UTC"},
		Patches:  []string{"/opt/harness/base/cordis.base.yml", "/opt/harness/overlay/cordis.mode.autonomous_agent.yml"},
	}

	got, err := b.Build(spec)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if got.Path != "/usr/bin/bwrap" {
		t.Fatalf("Path = %q", got.Path)
	}

	raw, err := os.ReadFile(filepath.Join("testdata", "isolated_agent.golden"))
	if err != nil {
		t.Fatalf("ReadFile golden: %v", err)
	}
	want := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if !reflect.DeepEqual(got.Args, want) {
		t.Fatalf("Build args mismatch:\ngot:\n%s\nwant:\n%s", strings.Join(got.Args, "\n"), strings.Join(want, "\n"))
	}
}

func TestBuildRejectsRedLines(t *testing.T) {
	b := NewBuilder(config.Defaults().Paths)

	// /proc overmount rejected.
	_, err := b.Build(OuterSpec{
		Slot:           0,
		Mode:           southboundv1.ModeCloudHost,
		Network:        southboundv1.NetworkShared,
		HostSlotRunDir: "/run/harness/slots/0",
		Mounts: []storage.MountPlan{
			{Kind: southboundv1.MountShared, HostPath: "/var/lib/harness/storage/x", Target: "/proc/kcore"},
		},
	})
	if !errors.Is(err, ErrProcOvermount) {
		t.Fatalf("expected ErrProcOvermount, got %v", err)
	}

	// Non-whitelisted env rejected.
	_, err = b.Build(OuterSpec{
		Slot:           0,
		Mode:           southboundv1.ModeCloudHost,
		HostSlotRunDir: "/run/harness/slots/0",
		Env:            map[string]string{"AWS_SECRET_ACCESS_KEY": "abc"},
	})
	if !errors.Is(err, ErrEnvNotWhitelist) {
		t.Fatalf("expected ErrEnvNotWhitelist, got %v", err)
	}

	// Secret-like value in whitelisted env rejected.
	_, err = b.Build(OuterSpec{
		Slot:           0,
		Mode:           southboundv1.ModeCloudHost,
		HostSlotRunDir: "/run/harness/slots/0",
		Env:            map[string]string{"NODE_OPTIONS": "Bearer supersecret"},
	})
	if !errors.Is(err, ErrSecretInEnv) {
		t.Fatalf("expected ErrSecretInEnv, got %v", err)
	}

	// Forbidden outer flags rejected directly.
	if err := ValidateOuterArgs([]string{"--disable-userns", "--", "true"}); !errors.Is(err, ErrForbiddenFlag) {
		t.Fatalf("expected ErrForbiddenFlag, got %v", err)
	}
	if err := ValidateOuterArgs([]string{"--ro-bind", "/proc", "/proc", "--", "true"}); !errors.Is(err, ErrProcOvermount) {
		t.Fatalf("expected ErrProcOvermount for --ro-bind /proc /proc, got %v", err)
	}
}
