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

// ErrInvalidConfig is returned when configuration validation fails.
var ErrInvalidConfig = errors.New("config: invalid configuration")

// Defaults returns a Config populated with safe, production-neutral defaults.
func Defaults() Config {
	return Config{
		ListenAddr:    ":8080",
		PublicBaseURL: "http://127.0.0.1:8080",
		DB: DBConfig{
			Driver: "sqlite",
			DSN:    ":memory:",
		},
		Auth: AuthConfig{
			TokenTTL: 24 * time.Hour,
		},
		Relays: RelaySeedConfig{
			CredentialTTL: 12 * time.Hour,
		},
		Supervisor: SupervisorConfig{
			LeaseTTL: 30 * time.Second,
		},
		CompatPrefixes:     []string{"/client"},
		WakeHoldTTL:        30 * time.Second,
		WakeRetryAfter:     1500 * time.Millisecond,
		EnableDSHExtension: true,
	}
}

// Load reads configuration from defaults, optional JSON file, and environment overrides.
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

	if v, ok := lookup("HARNESS_CONTROL_LISTEN_ADDR"); ok && strings.TrimSpace(v) != "" {
		cfg.ListenAddr = strings.TrimSpace(v)
	}
	if v, ok := lookup("HARNESS_CONTROL_PUBLIC_BASE_URL"); ok && strings.TrimSpace(v) != "" {
		cfg.PublicBaseURL = strings.TrimRight(strings.TrimSpace(v), "/")
	}

	// Database configuration (PostgreSQL 16 primary; SQLite for dev/tests).
	if v, ok := lookup("HARNESS_CONTROL_DB_DRIVER"); ok && strings.TrimSpace(v) != "" {
		cfg.DB.Driver = strings.ToLower(strings.TrimSpace(v))
	}
	if v, ok := lookup("HARNESS_CONTROL_DB_DSN"); ok && strings.TrimSpace(v) != "" {
		cfg.DB.DSN = strings.TrimSpace(v)
	} else if v, ok := lookup("DATABASE_URL"); ok && strings.TrimSpace(v) != "" {
		cfg.DB.DSN = strings.TrimSpace(v)
	} else if v, ok := lookup("HARNESS_CONTROL_POSTGRES_DSN"); ok && strings.TrimSpace(v) != "" {
		cfg.DB.Driver = "postgres"
		cfg.DB.DSN = strings.TrimSpace(v)
	}
	if strings.HasPrefix(cfg.DB.DSN, "postgres://") || strings.HasPrefix(cfg.DB.DSN, "postgresql://") || strings.Contains(cfg.DB.DSN, "host=") {
		cfg.DB.Driver = "postgres"
	}

	// Redis configuration (go-redis/v9).
	if v, ok := lookup("HARNESS_CONTROL_REDIS_URL"); ok && strings.TrimSpace(v) != "" {
		cfg.Redis.URL = strings.TrimSpace(v)
	} else if v, ok := lookup("REDIS_URL"); ok && strings.TrimSpace(v) != "" {
		cfg.Redis.URL = strings.TrimSpace(v)
	} else if v, ok := lookup("REDIS_ADDR"); ok && strings.TrimSpace(v) != "" {
		cfg.Redis.URL = strings.TrimSpace(v)
	}
	if v, ok := lookup("REDIS_PASSWORD"); ok && strings.TrimSpace(v) != "" {
		cfg.Redis.Password = strings.TrimSpace(v)
	}
	if v, ok := lookup("REDIS_DB"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n < 0 {
			return Config{}, fmt.Errorf("%w: REDIS_DB must be >= 0", ErrInvalidConfig)
		}
		cfg.Redis.DB = n
	}
	if v, ok := lookup("HARNESS_CONTROL_REDIS_PREFIX"); ok && strings.TrimSpace(v) != "" {
		cfg.Redis.KeyPrefix = strings.TrimSpace(v)
	}

	// Auth & Secrets.
	if v, ok := lookup("HARNESS_CONTROL_JWT_SECRET_FILE"); ok && strings.TrimSpace(v) != "" {
		cfg.Auth.JWTSecretFile = strings.TrimSpace(v)
	}
	if v, ok := lookup("HARNESS_CONTROL_JWT_SECRET"); ok && strings.TrimSpace(v) != "" {
		cfg.Auth.JWTSecret = strings.TrimSpace(v)
	}
	if v, ok := lookup("HARNESS_CONTROL_JWT_TTL"); ok && strings.TrimSpace(v) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("%w: HARNESS_CONTROL_JWT_TTL: %v", ErrInvalidConfig, err)
		}
		cfg.Auth.TokenTTL = d
	}
	if v, ok := lookup("HARNESS_CONTROL_RELAY_KEY_FILE"); ok && strings.TrimSpace(v) != "" {
		cfg.Auth.RelayCipherKeyFile = strings.TrimSpace(v)
	}
	if v, ok := lookup("HARNESS_CONTROL_RELAY_KEY"); ok && strings.TrimSpace(v) != "" {
		cfg.Auth.RelayCipherKey = strings.TrimSpace(v)
	}
	if v, ok := lookup("HARNESS_CONTROL_AUTH_API_KEYS_FILE"); ok && strings.TrimSpace(v) != "" {
		cfg.Auth.APIKeysFile = strings.TrimSpace(v)
	}

	// Relay seeds & ICE.
	if v, ok := lookup("HARNESS_CONTROL_TURN_URLS"); ok && strings.TrimSpace(v) != "" {
		cfg.Relays.TURNURLs = splitCSV(v)
	}
	if v, ok := lookup("HARNESS_CONTROL_TURN_SECRET_FILE"); ok && strings.TrimSpace(v) != "" {
		cfg.Relays.TURNSecretFile = strings.TrimSpace(v)
	}
	if v, ok := lookup("HARNESS_CONTROL_RELAY_MULTIADDRS"); ok && strings.TrimSpace(v) != "" {
		cfg.Relays.RelayMultiaddrs = splitCSV(v)
	}

	// Supervisor & leases.
	if v, ok := lookup("HARNESS_CONTROL_SUPERVISOR_TOKEN_FILE"); ok && strings.TrimSpace(v) != "" {
		cfg.Supervisor.BearerTokenFile = strings.TrimSpace(v)
	}
	if v, ok := lookup("HARNESS_CONTROL_LEASE_TTL"); ok && strings.TrimSpace(v) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("%w: HARNESS_CONTROL_LEASE_TTL: %v", ErrInvalidConfig, err)
		}
		cfg.Supervisor.LeaseTTL = d
	}

	// Compat & Wake.
	if v, ok := lookup("HARNESS_CONTROL_COMPAT_PREFIXES"); ok {
		if strings.TrimSpace(v) == "" {
			cfg.CompatPrefixes = nil
		} else {
			cfg.CompatPrefixes = splitCSV(v)
		}
	}
	if v, ok := lookup("HARNESS_CONTROL_WAKE_HOLD_TTL"); ok && strings.TrimSpace(v) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("%w: HARNESS_CONTROL_WAKE_HOLD_TTL: %v", ErrInvalidConfig, err)
		}
		cfg.WakeHoldTTL = d
	}
	if v, ok := lookup("HARNESS_CONTROL_WAKE_RETRY_AFTER"); ok && strings.TrimSpace(v) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("%w: HARNESS_CONTROL_WAKE_RETRY_AFTER: %v", ErrInvalidConfig, err)
		}
		cfg.WakeRetryAfter = d
	}

	// Pluggable extensions.
	if v, ok := lookup("HARNESS_ENABLE_DSH_EXTENSION"); ok && strings.TrimSpace(v) != "" {
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("%w: HARNESS_ENABLE_DSH_EXTENSION: %v", ErrInvalidConfig, err)
		}
		cfg.EnableDSHExtension = b
	}

	if err := Validate(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks configuration invariants.
func Validate(cfg Config) error {
	if strings.TrimSpace(cfg.ListenAddr) == "" {
		return fmt.Errorf("%w: listenAddr must not be empty", ErrInvalidConfig)
	}
	switch cfg.DB.Driver {
	case "postgres", "sqlite":
	default:
		return fmt.Errorf("%w: unsupported db.driver %q", ErrInvalidConfig, cfg.DB.Driver)
	}
	if cfg.DB.Driver == "postgres" && strings.TrimSpace(cfg.DB.DSN) == "" {
		return fmt.Errorf("%w: postgres DSN is required", ErrInvalidConfig)
	}
	if cfg.Auth.TokenTTL <= 0 {
		return fmt.Errorf("%w: auth.tokenTTL must be positive", ErrInvalidConfig)
	}
	if cfg.Relays.CredentialTTL <= 0 {
		return fmt.Errorf("%w: relays.credentialTTL must be positive", ErrInvalidConfig)
	}
	if cfg.Supervisor.LeaseTTL <= 0 {
		return fmt.Errorf("%w: supervisor.leaseTTL must be positive", ErrInvalidConfig)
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
