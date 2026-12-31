package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// EnvConfigFile is the environment variable pointing to an optional JSON config file.
const EnvConfigFile = "HARNESS_CONTROL_CONFIG"

// Sentinel errors returned by Validate.
var (
	ErrInvalidConfig = errors.New("config: invalid configuration")
)

// Defaults returns a Config populated with safe, production-neutral defaults.
func Defaults() Config {
	return Config{
		ListenAddr:    ":8080",
		PublicBaseURL: "http://127.0.0.1:8080",
		Auth: AuthConfig{
			Kind:        "builtin",
			CacheTTL:    60 * time.Second,
			TenantClaim: "tenant_id",
			UserClaim:   "user_id",
		},
		Persist: PersistConfig{
			Kind: "memory",
		},
		Signal: SignalConfig{
			Backend: "embedded-ws",
		},
		ICE: ICEConfig{
			CredentialTTL: 12 * time.Hour,
		},
		Scheduler: SchedulerConfig{
			SupervisorAuth: "bearer",
			LeaseTTL:       30 * time.Second,
		},
		Autoscale: AutoscaleConfig{
			MinWarmSlots:           2,
			TargetUtilization:      0.75,
			ScaleDownStabilization: 5 * time.Minute,
			WriteDeletionCost:      false,
			Namespace:              "default",
		},
		CompatPrefixes: []string{"/client"},
		ConsoleEnabled: true,
		Policy: PolicyConfig{
			WebhookTimeout:   1500 * time.Millisecond,
			WebhookSWRWindow: 60 * time.Second,
		},
		WakeHoldTTL:    30 * time.Second,
		WakeRetryAfter: 1500 * time.Millisecond,
	}
}

// Load reads configuration from defaults, optional JSON file (HARNESS_CONTROL_CONFIG),
// and environment variable overrides, then validates the resulting Config.
func Load() (Config, error) {
	return LoadFrom(os.LookupEnv)
}

// LoadFrom is the testable variant of Load using a custom environment lookup function.
func LoadFrom(lookup func(string) (string, bool)) (Config, error) {
	cfg := Defaults()

	if path, ok := lookup(EnvConfigFile); ok && strings.TrimSpace(path) != "" {
		raw, err := os.ReadFile(strings.TrimSpace(path))
		if err != nil {
			return Config{}, fmt.Errorf("config: read %s: %w", path, err)
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return Config{}, fmt.Errorf("config: parse %s: %w", path, err)
		}
	}

	if v, ok := lookup("HARNESS_CONTROL_LISTEN_ADDR"); ok && v != "" {
		cfg.ListenAddr = v
	}
	if v, ok := lookup("HARNESS_CONTROL_PUBLIC_BASE_URL"); ok && v != "" {
		cfg.PublicBaseURL = strings.TrimRight(v, "/")
	}
	if v, ok := lookup("HARNESS_CONTROL_AUTH_KIND"); ok && v != "" {
		cfg.Auth.Kind = v
	}
	if v, ok := lookup("HARNESS_CONTROL_AUTH_JWKS_URL"); ok && v != "" {
		cfg.Auth.JWKSURL = v
	}
	if v, ok := lookup("HARNESS_CONTROL_AUTH_OIDC_ISSUER"); ok && v != "" {
		cfg.Auth.OIDCIssuer = v
	}
	if v, ok := lookup("HARNESS_CONTROL_AUTH_INTROSPECT_URL"); ok && v != "" {
		cfg.Auth.IntrospectURL = v
	}
	if v, ok := lookup("HARNESS_CONTROL_AUTH_API_KEYS_FILE"); ok && v != "" {
		cfg.Auth.APIKeysFile = v
	}
	if v, ok := lookup("HARNESS_CONTROL_AUTH_DEFAULT_TENANT"); ok && strings.TrimSpace(v) != "" {
		cfg.Auth.DefaultTenant = strings.TrimSpace(v)
	}
	if v, ok := lookup("HARNESS_CONTROL_CONSOLE_ENABLED"); ok && strings.TrimSpace(v) != "" {
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("%w: HARNESS_CONTROL_CONSOLE_ENABLED: %v", ErrInvalidConfig, err)
		}
		cfg.ConsoleEnabled = b
	}
	if v, ok := lookup("HARNESS_CONTROL_POLICY_WEBHOOK_URL"); ok && strings.TrimSpace(v) != "" {
		cfg.Policy.WebhookURL = strings.TrimSpace(v)
	}
	if v, ok := lookup("HARNESS_CONTROL_POLICY_WEBHOOK_SECRET_FILE"); ok && strings.TrimSpace(v) != "" {
		cfg.Policy.WebhookSecretFile = strings.TrimSpace(v)
	}
	if v, ok := lookup("HARNESS_CONTROL_POLICY_WEBHOOK_ALLOW_PRIVATE"); ok && strings.TrimSpace(v) != "" {
		if b, err := strconv.ParseBool(strings.TrimSpace(v)); err == nil {
			cfg.Policy.WebhookAllowPrivate = b
		}
	}
	if v, ok := lookup("HARNESS_CONTROL_POLICY_WEBHOOK_ALLOWED_CIDRS"); ok && strings.TrimSpace(v) != "" {
		cfg.Policy.WebhookAllowedCIDRs = splitCSV(v)
	}
	if v, ok := lookup("HARNESS_CONTROL_POLICY_ALLOW_IMPLICIT_SERVICE"); ok && strings.TrimSpace(v) != "" {
		if b, err := strconv.ParseBool(strings.TrimSpace(v)); err == nil {
			cfg.Policy.AllowImplicitServiceAccess = b
		}
	}
	if v, ok := lookup("HARNESS_CONTROL_AUTH_CACHE_TTL"); ok && v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return Config{}, fmt.Errorf("%w: HARNESS_CONTROL_AUTH_CACHE_TTL: %v", ErrInvalidConfig, err)
		}
		cfg.Auth.CacheTTL = d
	}
	if v, ok := lookup("HARNESS_CONTROL_PERSIST_KIND"); ok && v != "" {
		cfg.Persist.Kind = v
	}
	if v, ok := lookup("HARNESS_CONTROL_REDIS_URL"); ok && strings.TrimSpace(v) != "" {
		cfg.Persist.RedisURL = strings.TrimSpace(v)
	}
	if v, ok := lookup("REDIS_ADDR"); ok && strings.TrimSpace(v) != "" && cfg.Persist.RedisURL == "" {
		cfg.Persist.RedisURL = strings.TrimSpace(v)
	}
	if v, ok := lookup("HARNESS_CONTROL_SIGNAL_BACKEND"); ok && v != "" {
		cfg.Signal.Backend = v
	}
	if v, ok := lookup("HARNESS_CONTROL_CENTRIFUGO_URL"); ok && v != "" {
		cfg.Signal.CentrifugoURL = v
	}
	if v, ok := lookup("HARNESS_CONTROL_TURN_URLS"); ok && v != "" {
		cfg.ICE.TURNURLs = splitCSV(v)
	}
	if v, ok := lookup("HARNESS_CONTROL_TURN_SECRET_FILE"); ok && v != "" {
		cfg.ICE.TURNSecretFile = v
	}
	if v, ok := lookup("HARNESS_CONTROL_RELAY_MULTIADDRS"); ok && v != "" {
		cfg.ICE.RelayMultiaddrs = splitCSV(v)
	}
	if v, ok := lookup("HARNESS_CONTROL_SUPERVISOR_SERVICE"); ok && v != "" {
		cfg.Scheduler.SupervisorService = v
	}
	if v, ok := lookup("HARNESS_CONTROL_SUPERVISOR_AUTH"); ok && v != "" {
		cfg.Scheduler.SupervisorAuth = v
	}
	if v, ok := lookup("HARNESS_CONTROL_LEASE_TTL"); ok && v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return Config{}, fmt.Errorf("%w: HARNESS_CONTROL_LEASE_TTL: %v", ErrInvalidConfig, err)
		}
		cfg.Scheduler.LeaseTTL = d
	}
	if v, ok := lookup("HARNESS_CONTROL_MIN_WARM_SLOTS"); ok && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return Config{}, fmt.Errorf("%w: HARNESS_CONTROL_MIN_WARM_SLOTS: %v", ErrInvalidConfig, err)
		}
		cfg.Autoscale.MinWarmSlots = n
	}
	if v, ok := lookup("HARNESS_CONTROL_TARGET_UTILIZATION"); ok && v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return Config{}, fmt.Errorf("%w: HARNESS_CONTROL_TARGET_UTILIZATION: %v", ErrInvalidConfig, err)
		}
		cfg.Autoscale.TargetUtilization = f
	}
	if v, ok := lookup("HARNESS_CONTROL_COMPAT_PREFIXES"); ok {
		if strings.TrimSpace(v) == "" {
			cfg.CompatPrefixes = nil
		} else {
			cfg.CompatPrefixes = splitCSV(v)
		}
	}
	if v, ok := lookup("HARNESS_CONTROL_WAKE_HOLD_TTL"); ok && v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return Config{}, fmt.Errorf("%w: HARNESS_CONTROL_WAKE_HOLD_TTL: %v", ErrInvalidConfig, err)
		}
		cfg.WakeHoldTTL = d
	}
	if v, ok := lookup("HARNESS_CONTROL_WAKE_RETRY_AFTER"); ok && v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return Config{}, fmt.Errorf("%w: HARNESS_CONTROL_WAKE_RETRY_AFTER: %v", ErrInvalidConfig, err)
		}
		cfg.WakeRetryAfter = d
	}

	if err := Validate(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks invariants on Config.
func Validate(cfg Config) error {
	if strings.TrimSpace(cfg.ListenAddr) == "" {
		return fmt.Errorf("%w: listenAddr must not be empty", ErrInvalidConfig)
	}
	switch cfg.Auth.Kind {
	case "builtin", "oidc", "jwt-jwks", "introspect":
	default:
		return fmt.Errorf("%w: unsupported auth.kind %q", ErrInvalidConfig, cfg.Auth.Kind)
	}
	if cfg.Auth.Kind == "jwt-jwks" && cfg.Auth.JWKSURL == "" {
		return fmt.Errorf("%w: auth.jwksURL is required for jwt-jwks", ErrInvalidConfig)
	}
	if cfg.Auth.Kind == "oidc" && cfg.Auth.OIDCIssuer == "" {
		return fmt.Errorf("%w: auth.oidcIssuer is required for oidc", ErrInvalidConfig)
	}
	if cfg.Auth.Kind == "introspect" && cfg.Auth.IntrospectURL == "" {
		return fmt.Errorf("%w: auth.introspectURL is required for introspect", ErrInvalidConfig)
	}
	if cfg.Auth.CacheTTL <= 0 {
		return fmt.Errorf("%w: auth.cacheTTL must be positive", ErrInvalidConfig)
	}
	switch cfg.Persist.Kind {
	case "memory", "postgres+redis":
	default:
		return fmt.Errorf("%w: unsupported persist.kind %q", ErrInvalidConfig, cfg.Persist.Kind)
	}
	switch cfg.Signal.Backend {
	case "embedded-ws", "centrifugo":
	default:
		return fmt.Errorf("%w: unsupported signal.backend %q", ErrInvalidConfig, cfg.Signal.Backend)
	}
	if cfg.Signal.Backend == "centrifugo" && cfg.Signal.CentrifugoURL == "" {
		return fmt.Errorf("%w: signal.centrifugoURL is required for centrifugo backend", ErrInvalidConfig)
	}
	if cfg.ICE.CredentialTTL <= 0 {
		return fmt.Errorf("%w: ice.credentialTTL must be positive", ErrInvalidConfig)
	}
	if cfg.Scheduler.LeaseTTL <= 0 {
		return fmt.Errorf("%w: scheduler.leaseTTL must be positive", ErrInvalidConfig)
	}
	if cfg.Autoscale.MinWarmSlots < 0 {
		return fmt.Errorf("%w: autoscale.minWarmSlots must be >= 0", ErrInvalidConfig)
	}
	if cfg.Autoscale.TargetUtilization <= 0 || cfg.Autoscale.TargetUtilization > 1 {
		return fmt.Errorf("%w: autoscale.targetUtilization must be in (0, 1]", ErrInvalidConfig)
	}
	if cfg.WakeHoldTTL <= 0 {
		return fmt.Errorf("%w: wakeHoldTTL must be positive", ErrInvalidConfig)
	}
	if cfg.WakeRetryAfter <= 0 {
		return fmt.Errorf("%w: wakeRetryAfter must be positive", ErrInvalidConfig)
	}
	for _, prefix := range cfg.CompatPrefixes {
		if !strings.HasPrefix(prefix, "/") {
			return fmt.Errorf("%w: compat prefix %q must start with '/'", ErrInvalidConfig, prefix)
		}
	}
	return nil
}

func splitCSV(v string) []string {
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}
