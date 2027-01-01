package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	southboundv1 "github.com/FusionSync/fusion-control/pkg/southbound/v1"
)

func TestLoadEnvAndFile(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "sup.json")
	if err := os.WriteFile(cfgFile, []byte(`{"ListenAddr":":9443","SlotsMax":12}`), 0o600); err != nil {
		t.Fatal(err)
	}

	loader := NewLoader()
	cfg, err := loader.Load([]string{
		EnvConfigFile + "=" + cfgFile,
		EnvSlotsMax + "=16",
		EnvStorageRoot + "=" + dir,
		EnvMode + "=autonomous_agent",
		EnvNetworkDefault + "=isolated",
		EnvProfilesDir + "=" + dir,
		EnvDefaultProfile + "=static-web",
		EnvAllowLandlockFallback + "=true",
		EnvIdleConfirm + "=5s",
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DefaultProfile != "static-web" || cfg.Paths.ProfilesDir != dir {
		t.Fatalf("profile config = (%q, %q)", cfg.DefaultProfile, cfg.Paths.ProfilesDir)
	}
	if cfg.ListenAddr != ":9443" {
		t.Fatalf("ListenAddr = %q", cfg.ListenAddr)
	}
	if cfg.SlotsMax != 16 {
		t.Fatalf("SlotsMax = %d", cfg.SlotsMax)
	}
	if cfg.DefaultMode != southboundv1.ModeAutonomousAgent {
		t.Fatalf("DefaultMode = %q", cfg.DefaultMode)
	}
	if cfg.DefaultNetwork != southboundv1.NetworkIsolated {
		t.Fatalf("DefaultNetwork = %q", cfg.DefaultNetwork)
	}
	if !cfg.AllowLandlockFallback {
		t.Fatal("expected AllowLandlockFallback=true")
	}
	if cfg.Timeouts.IdleConfirm != 5*time.Second {
		t.Fatalf("IdleConfirm = %v", cfg.Timeouts.IdleConfirm)
	}
}

func TestLoadValidationErrors(t *testing.T) {
	loader := NewLoader()
	if _, err := loader.Load([]string{EnvSlotsMax + "=0"}); err == nil {
		t.Fatal("expected error for slotsMax=0")
	}
	if _, err := loader.Load([]string{EnvStorageRoot + "=relative/dir"}); err == nil {
		t.Fatal("expected error for relative storageRoot")
	}
	if _, err := loader.Load([]string{EnvAPIAuth + "=basic"}); err == nil {
		t.Fatal("expected error for unsupported apiAuth")
	}
}
