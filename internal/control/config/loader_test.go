package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDefaultsValid(t *testing.T) {
	cfg := Defaults()
	if err := Validate(cfg); err != nil {
		t.Fatalf("Defaults() should be valid, got: %v", err)
	}
	if cfg.WakeHoldTTL != 30*time.Second || cfg.WakeRetryAfter != 1500*time.Millisecond {
		t.Fatalf("unexpected wake defaults: hold=%v retry=%v", cfg.WakeHoldTTL, cfg.WakeRetryAfter)
	}
}

func TestLoadFromFileAndEnvOverride(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "control.json")
	content := `{"ListenAddr":":9090","Auth":{"Kind":"builtin","CacheTTL":30000000000},"Autoscale":{"MinWarmSlots":4,"TargetUtilization":0.8}}`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{
		EnvConfigFile:                 cfgPath,
		"HARNESS_CONTROL_LISTEN_ADDR": ":18080",
		"HARNESS_CONTROL_TURN_URLS":   "stun:stun.example:3478, turn:turn.example:3478",
	}
	cfg, err := LoadFrom(func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	})
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.ListenAddr != ":18080" {
		t.Fatalf("expected env override :18080, got %q", cfg.ListenAddr)
	}
	if cfg.Autoscale.MinWarmSlots != 4 {
		t.Fatalf("expected file value MinWarmSlots=4, got %d", cfg.Autoscale.MinWarmSlots)
	}
	if len(cfg.ICE.TURNURLs) != 2 {
		t.Fatalf("expected 2 TURN URLs, got %v", cfg.ICE.TURNURLs)
	}
}

func TestValidateRejectsInvalid(t *testing.T) {
	cfg := Defaults()
	cfg.Auth.Kind = "jwt-jwks"
	if err := Validate(cfg); err == nil {
		t.Fatal("expected error for missing jwksURL")
	}

	cfg = Defaults()
	cfg.Autoscale.TargetUtilization = 1.5
	if err := Validate(cfg); err == nil {
		t.Fatal("expected error for targetUtilization > 1")
	}

	cfg = Defaults()
	cfg.CompatPrefixes = []string{"client"}
	if err := Validate(cfg); err == nil {
		t.Fatal("expected error for compat prefix without leading slash")
	}
}
