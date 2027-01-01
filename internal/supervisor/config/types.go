package config

import (
	"time"

	southboundv1 "github.com/FusionSync/harness-control/pkg/southbound/v1"
)

// APIAuthMode selects northbound authentication.
type APIAuthMode string

const (
	APIAuthMTLS   APIAuthMode = "mtls"
	APIAuthBearer APIAuthMode = "bearer"
)

// Environment variable names (the frozen public configuration surface).
const (
	EnvConfigFile            = "HARNESS_SUPERVISOR_CONFIG"
	EnvListenAddr            = "HARNESS_SUPERVISOR_LISTEN"       // default ":8443"
	EnvAPIAuth               = "HARNESS_SUPERVISOR_API_AUTH"     // mtls | bearer
	EnvAPIKeyFile            = "HARNESS_SUPERVISOR_API_KEY_FILE" // bearer key file (never an env value)
	EnvSlotsMax              = "HARNESS_SLOTS_MAX"
	EnvStorageRoot           = "HARNESS_STORAGE_ROOT"    // mount sources must resolve under it
	EnvMode                  = "HARNESS_MODE"            // default mode
	EnvAllowLandlockFallback = "ALLOW_LANDLOCK_FALLBACK" // L3, dev only
	EnvNetworkDefault        = "HARNESS_NETWORK_DEFAULT" // shared | isolated
)

// Paths groups the runtime layout (docs/architecture/08 §3.3).
type Paths struct {
	HarnessRoot string // /opt/harness
	NodeBin     string // /opt/harness/node/bin/node
	DSHEntry    string // /opt/harness/dsh/lib/bin.js
	Bootstrap   string // /opt/harness/serve/bootstrap.mjs
	BasePatch   string // /opt/harness/base/cordis.base.yml
	OverlayDir  string // /opt/harness/overlay
	EmptyFile   string // /opt/harness/empty
	Bwrap       string // /usr/bin/bwrap
	Pasta       string // optional
	RunDir      string // /run/harness/slots (host side, 0700 per slot)
	StorageRoot string
}

// Timeouts groups lifecycle deadlines.
type Timeouts struct {
	StartReady       time.Duration // Starting -> Ready, default 10s
	IdleSuspendAfter time.Duration // default 30m
	IdleConfirm      time.Duration // second confirmation, default 60s
	DrainDeadline    time.Duration // default 10m
	StopGrace        time.Duration // SIGTERM grace, default 10s
	RevokeDeadline   time.Duration // default 2s (alert at 1.5s)
}

// Config is the immutable supervisor configuration.
type Config struct {
	ListenAddr            string
	APIAuth               APIAuthMode
	APIKeyFile            string
	TLSCertFile           string
	TLSKeyFile            string
	TLSClientCAFile       string
	SlotsMax              int
	DefaultMode           southboundv1.Mode
	DefaultNetwork        southboundv1.NetworkMode
	DefaultLimits         southboundv1.Limits
	AllowLandlockFallback bool
	Paths                 Paths
	Timeouts              Timeouts
}

// Loader loads and validates configuration.
type Loader interface {
	Load(environ []string) (Config, error)
}
