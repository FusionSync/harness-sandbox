package config

import "time"

// Config is the immutable harness-control configuration.
type Config struct {
	ListenAddr     string
	PublicBaseURL  string
	Auth           AuthConfig
	Persist        PersistConfig
	Signal         SignalConfig
	ICE            ICEConfig
	Scheduler      SchedulerConfig
	Autoscale      AutoscaleConfig
	Webhooks       []WebhookTarget
	CompatPrefixes []string      // e.g. ["/client"]; empty disables compat
	WakeHoldTTL    time.Duration // default 30s
	WakeRetryAfter time.Duration // default 1500ms
}

// AuthConfig selects the AuthProvider.
type AuthConfig struct {
	Kind          string // builtin | oidc | jwt-jwks | introspect
	JWKSURL       string
	OIDCIssuer    string
	IntrospectURL string
	CacheTTL      time.Duration // introspect cache, default 60s
	TenantClaim   string
	UserClaim     string
	APIKeysFile   string
}

// PersistConfig selects storage adapters.
type PersistConfig struct {
	Kind        string // memory | postgres+redis
	PostgresDSN string // file reference preferred; never logged
	RedisURL    string
}

// SignalConfig selects the signaling backend.
type SignalConfig struct {
	Backend       string // embedded-ws | centrifugo
	CentrifugoURL string
}

// ICEConfig configures TURN REST credentials and relays.
type ICEConfig struct {
	TURNURLs        []string
	TURNSecretFile  string
	CredentialTTL   time.Duration
	RelayMultiaddrs []string
}

// SchedulerConfig configures runtime backends.
type SchedulerConfig struct {
	SupervisorService string // headless Service DNS of supervisor Pods
	SupervisorAuth    string // mtls | bearer
	LeaseTTL          time.Duration
}

// AutoscaleConfig configures watermark scaling.
type AutoscaleConfig struct {
	MinWarmSlots           int
	TargetUtilization      float64 // slotsUsed/slotsTotal
	ScaleDownStabilization time.Duration
	WriteDeletionCost      bool
	Namespace              string
}

// WebhookTarget is one outbound webhook subscriber.
type WebhookTarget struct {
	URL        string
	SecretFile string
	Events     []string
}
