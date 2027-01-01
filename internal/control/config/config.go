package config

import "time"

// Config is the immutable harness-control v2 configuration.
type Config struct {
	ListenAddr         string
	PublicBaseURL      string
	DB                 DBConfig
	Redis              RedisConfig
	Auth               AuthConfig
	Relays             RelaySeedConfig
	Supervisor         SupervisorConfig
	CompatPrefixes     []string      // e.g. ["/client"]; empty disables compat
	WakeHoldTTL        time.Duration // default 30s
	WakeRetryAfter     time.Duration // default 1500ms
	EnableDSHExtension bool          // HARNESS_ENABLE_DSH_EXTENSION (default true)
}

// DBConfig configures PostgreSQL 16 (production) or pure-Go SQLite (dev/tests).
type DBConfig struct {
	Driver string // "postgres" | "sqlite"
	DSN    string // Postgres DSN or SQLite file path / ":memory:"
}

// RedisConfig configures go-redis/v9 for distributed locks, leases, and node presence.
type RedisConfig struct {
	URL       string // redis://... or host:port
	Password  string
	DB        int
	KeyPrefix string
}

// AuthConfig configures standalone JWT signing, optional static API keys, and relay encryption.
type AuthConfig struct {
	JWTSecretFile      string
	JWTSecret          string
	TokenTTL           time.Duration // default 24h
	RelayCipherKeyFile string
	RelayCipherKey     string
	APIKeysFile        string
}

// RelaySeedConfig optionally seeds relay_endpoints on startup from env vars.
type RelaySeedConfig struct {
	TURNURLs        []string
	TURNSecretFile  string
	RelayMultiaddrs []string
	CredentialTTL   time.Duration
}

// SupervisorConfig configures fixed-container harness-supervisor connectivity.
type SupervisorConfig struct {
	BearerTokenFile string
	LeaseTTL        time.Duration
}
