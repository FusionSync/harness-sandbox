package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	southboundv1 "github.com/FusionSync/harness-control/pkg/southbound/v1"
)

// Optional path/timeout/TLS environment variable overrides.
const (
	EnvRunDir            = "HARNESS_RUN_DIR"
	EnvBwrapBin          = "HARNESS_BWRAP_BIN"
	EnvPastaBin          = "HARNESS_PASTA_BIN"
	EnvNodeBin           = "HARNESS_NODE_BIN"
	EnvDSHEntry          = "HARNESS_DSH_ENTRY"
	EnvBootstrapPath     = "HARNESS_BOOTSTRAP_PATH"
	EnvBasePatch         = "HARNESS_BASE_PATCH"
	EnvOverlayDir        = "HARNESS_OVERLAY_DIR"
	EnvEmptyFile         = "HARNESS_EMPTY_FILE"
	EnvTLSCertFile       = "HARNESS_TLS_CERT_FILE"
	EnvTLSKeyFile        = "HARNESS_TLS_KEY_FILE"
	EnvTLSClientCAFile   = "HARNESS_TLS_CLIENT_CA_FILE"
	EnvStartReadyTimeout = "HARNESS_START_READY_TIMEOUT"
	EnvIdleSuspendAfter  = "HARNESS_IDLE_SUSPEND_AFTER"
	EnvIdleConfirm       = "HARNESS_IDLE_CONFIRM"
	EnvRevokeDeadline    = "HARNESS_REVOKE_DEADLINE"
)

// Defaults returns the frozen default supervisor configuration.
func Defaults() Config {
	return Config{
		ListenAddr:     ":8443",
		APIAuth:        APIAuthBearer,
		SlotsMax:       8,
		DefaultMode:    southboundv1.ModeCloudHost,
		DefaultNetwork: southboundv1.NetworkShared,
		DefaultLimits: southboundv1.Limits{
			MemoryMiB: 1536,
			CPUMilli:  1000,
			Pids:      512,
			TmpMiB:    256,
			HeapMiB:   768,
		},
		Paths: Paths{
			HarnessRoot: "/opt/harness",
			NodeBin:     "/opt/harness/node/bin/node",
			DSHEntry:    "/opt/harness/dsh/lib/bin.js",
			Bootstrap:   "/opt/harness/serve/bootstrap.mjs",
			BasePatch:   "/opt/harness/base/cordis.base.yml",
			OverlayDir:  "/opt/harness/overlay",
			EmptyFile:   "/opt/harness/empty",
			Bwrap:       "/usr/bin/bwrap",
			Pasta:       "pasta",
			RunDir:      "/run/harness/slots",
			StorageRoot: "/var/lib/harness/storage",
		},
		Timeouts: Timeouts{
			StartReady:       10 * time.Second,
			IdleSuspendAfter: 30 * time.Minute,
			IdleConfirm:      60 * time.Second,
			DrainDeadline:    10 * time.Minute,
			StopGrace:        10 * time.Second,
			RevokeDeadline:   2 * time.Second,
		},
	}
}

// EnvLoader loads configuration from an optional JSON file plus environment variables.
type EnvLoader struct{}

// NewLoader returns the default Loader implementation.
func NewLoader() Loader {
	return EnvLoader{}
}

// Load parses optional HARNESS_SUPERVISOR_CONFIG JSON file and overlays env vars.
func (EnvLoader) Load(environ []string) (Config, error) {
	cfg := Defaults()
	env := parseEnviron(environ)

	if path := strings.TrimSpace(env[EnvConfigFile]); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return Config{}, fmt.Errorf("config: read %q: %w", path, err)
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return Config{}, fmt.Errorf("config: parse %q: %w", path, err)
		}
	}

	if v := strings.TrimSpace(env[EnvListenAddr]); v != "" {
		cfg.ListenAddr = v
	}
	if v := strings.TrimSpace(env[EnvAPIAuth]); v != "" {
		cfg.APIAuth = APIAuthMode(v)
	}
	if v := strings.TrimSpace(env[EnvAPIKeyFile]); v != "" {
		cfg.APIKeyFile = v
	}
	if v := strings.TrimSpace(env[EnvTLSCertFile]); v != "" {
		cfg.TLSCertFile = v
	}
	if v := strings.TrimSpace(env[EnvTLSKeyFile]); v != "" {
		cfg.TLSKeyFile = v
	}
	if v := strings.TrimSpace(env[EnvTLSClientCAFile]); v != "" {
		cfg.TLSClientCAFile = v
	}
	if v := strings.TrimSpace(env[EnvSlotsMax]); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return Config{}, fmt.Errorf("config: invalid %s=%q: %w", EnvSlotsMax, v, err)
		}
		cfg.SlotsMax = n
	}
	if v := strings.TrimSpace(env[EnvStorageRoot]); v != "" {
		cfg.Paths.StorageRoot = v
	}
	if v := strings.TrimSpace(env[EnvMode]); v != "" {
		cfg.DefaultMode = southboundv1.Mode(v)
	}
	if v := strings.TrimSpace(env[EnvNetworkDefault]); v != "" {
		cfg.DefaultNetwork = southboundv1.NetworkMode(v)
	}
	if v := strings.TrimSpace(env[EnvAllowLandlockFallback]); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("config: invalid %s=%q: %w", EnvAllowLandlockFallback, v, err)
		}
		cfg.AllowLandlockFallback = b
	}

	if v := strings.TrimSpace(env[EnvRunDir]); v != "" {
		cfg.Paths.RunDir = v
	}
	if v := strings.TrimSpace(env[EnvBwrapBin]); v != "" {
		cfg.Paths.Bwrap = v
	}
	if v := strings.TrimSpace(env[EnvPastaBin]); v != "" {
		cfg.Paths.Pasta = v
	}
	if v := strings.TrimSpace(env[EnvNodeBin]); v != "" {
		cfg.Paths.NodeBin = v
	}
	if v := strings.TrimSpace(env[EnvDSHEntry]); v != "" {
		cfg.Paths.DSHEntry = v
	}
	if v := strings.TrimSpace(env[EnvBootstrapPath]); v != "" {
		cfg.Paths.Bootstrap = v
	}
	if v := strings.TrimSpace(env[EnvBasePatch]); v != "" {
		cfg.Paths.BasePatch = v
	}
	if v := strings.TrimSpace(env[EnvOverlayDir]); v != "" {
		cfg.Paths.OverlayDir = v
	}
	if v := strings.TrimSpace(env[EnvEmptyFile]); v != "" {
		cfg.Paths.EmptyFile = v
	}

	if err := parseDurationEnv(env, EnvStartReadyTimeout, &cfg.Timeouts.StartReady); err != nil {
		return Config{}, err
	}
	if err := parseDurationEnv(env, EnvIdleSuspendAfter, &cfg.Timeouts.IdleSuspendAfter); err != nil {
		return Config{}, err
	}
	if err := parseDurationEnv(env, EnvIdleConfirm, &cfg.Timeouts.IdleConfirm); err != nil {
		return Config{}, err
	}
	if err := parseDurationEnv(env, EnvRevokeDeadline, &cfg.Timeouts.RevokeDeadline); err != nil {
		return Config{}, err
	}

	if err := Validate(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks configuration invariants.
func Validate(cfg Config) error {
	if strings.TrimSpace(cfg.ListenAddr) == "" {
		return errors.New("config: listenAddr is required")
	}
	switch cfg.APIAuth {
	case APIAuthBearer, APIAuthMTLS:
	default:
		return fmt.Errorf("config: unsupported apiAuth %q", cfg.APIAuth)
	}
	if cfg.SlotsMax <= 0 {
		return fmt.Errorf("config: slotsMax must be > 0, got %d", cfg.SlotsMax)
	}
	switch cfg.DefaultMode {
	case southboundv1.ModeCloudHost, southboundv1.ModeAutonomousAgent, southboundv1.ModeStandalonePair:
	default:
		return fmt.Errorf("config: invalid defaultMode %q", cfg.DefaultMode)
	}
	switch cfg.DefaultNetwork {
	case southboundv1.NetworkShared, southboundv1.NetworkIsolated:
	default:
		return fmt.Errorf("config: invalid defaultNetwork %q", cfg.DefaultNetwork)
	}
	if !filepath.IsAbs(cfg.Paths.StorageRoot) {
		return fmt.Errorf("config: storageRoot %q must be absolute", cfg.Paths.StorageRoot)
	}
	if !filepath.IsAbs(cfg.Paths.RunDir) {
		return fmt.Errorf("config: runDir %q must be absolute", cfg.Paths.RunDir)
	}
	if cfg.Timeouts.StartReady <= 0 || cfg.Timeouts.StopGrace <= 0 || cfg.Timeouts.RevokeDeadline <= 0 {
		return errors.New("config: lifecycle timeouts must be positive")
	}
	return nil
}

func parseEnviron(environ []string) map[string]string {
	m := make(map[string]string, len(environ))
	for _, entry := range environ {
		if k, v, ok := strings.Cut(entry, "="); ok {
			m[k] = v
		}
	}
	return m
}

func parseDurationEnv(env map[string]string, key string, dst *time.Duration) error {
	v := strings.TrimSpace(env[key])
	if v == "" {
		return nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fmt.Errorf("config: invalid %s=%q: %w", key, v, err)
	}
	*dst = d
	return nil
}
