package config

import (
	"time"

	southboundv1 "github.com/FusionSync/fusion-control/pkg/southbound/v1"
)

// APIAuthMode selects northbound authentication.
type APIAuthMode string

const (
	APIAuthMTLS   APIAuthMode = "mtls"
	APIAuthBearer APIAuthMode = "bearer"
)

// Environment variable names (the frozen public configuration surface).
const (
	EnvConfigFile            = "FUSION_SUPERVISOR_CONFIG"
	EnvListenAddr            = "FUSION_SUPERVISOR_LISTEN"       // default ":8443"
	EnvAPIAuth               = "FUSION_SUPERVISOR_API_AUTH"     // mtls | bearer
	EnvAPIKeyFile            = "FUSION_SUPERVISOR_API_KEY_FILE" // bearer key file (never an env value)
	EnvSlotsMax              = "FUSION_SLOTS_MAX"
	EnvStorageRoot           = "FUSION_STORAGE_ROOT"     // mount sources must resolve under it
	EnvMode                  = "FUSION_MODE"             // default mode
	EnvAllowLandlockFallback = "ALLOW_LANDLOCK_FALLBACK" // L3, dev only
	EnvNetworkDefault        = "FUSION_NETWORK_DEFAULT"  // shared | isolated
	EnvProfilesDir           = "FUSION_PROFILES_DIR"     // list-separated profile dirs/files
	EnvDefaultProfile        = "FUSION_DEFAULT_PROFILE"  // default runtime profile name
)

// Paths groups the generic runtime layout under /opt/fusion.
type Paths struct {
	FusionRoot  string // /opt/fusion
	NodeBin     string // /opt/fusion/node/bin/node (optional template helper)
	Bootstrap   string // /opt/fusion/serve/bootstrap.mjs (optional template helper)
	OverlayDir  string // /opt/fusion/overlay (optional read-only overlay directory)
	ProfilesDir string // /opt/fusion/profiles (list-separated runtime profile dirs/files)
	EmptyFile   string // /opt/fusion/empty
	Bwrap       string // /usr/bin/bwrap
	Pasta       string // optional
	RunDir      string // /run/fusion/slots (host side, 0700 per slot)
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
	DefaultProfile        string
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
