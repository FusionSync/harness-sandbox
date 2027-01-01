package profilesv1

import _ "embed"

// SchemaJSON is the embedded JSON Schema (Draft 2020-12) for fusion.supervisor/v1 runtime profiles.
//
//go:embed profile.schema.json
var SchemaJSON []byte

const (
	// APIVersionV1 is the canonical apiVersion for v1 runtime profiles.
	APIVersionV1 = "fusion.supervisor/v1"
	// KindRuntimeProfile is the canonical kind for v1 runtime profiles.
	KindRuntimeProfile = "RuntimeProfile"
)

// Default in-slot paths when a profile omits individual mount mappings or workingDir.
const (
	DefaultAppHomePath   = "/home/sandbox/.app"
	DefaultWorkspacePath = "/home/sandbox/workspace"
	DefaultCachePath     = "/home/sandbox/.cache"
	DefaultSharedPath    = "/home/sandbox/shared"
	DefaultWorkingDir    = "/home/sandbox/workspace"
	DefaultSlotRunDir    = "/run/fusion/slot"
)

// Secret names available to profiles for fd3 or tmpfs-file delivery.
const (
	SecretIngressToken    = "ingressToken"
	SecretSupervisorToken = "supervisorToken"
	SecretInternalToken   = "internalToken"
)

// Ingress transport types.
const (
	IngressUnix = "unix"
	IngressTCP  = "tcp"
	IngressNone = "none"
)

// Ingress authentication modes.
const (
	IngressAuthNone   = "none"
	IngressAuthBearer = "bearer"
)

// HealthCheck types.
const (
	HealthCheckHTTP   = "http"
	HealthCheckSocket = "socket"
	HealthCheckExec   = "exec"
)

// HealthCheck HTTP auth modes.
const (
	HealthAuthNone       = "none"
	HealthAuthSupervisor = "supervisor"
	HealthAuthIngress    = "ingress"
)

// Mask kinds supported by fusion-inner-bwrap.
const (
	MaskROBindEmpty = "ro-bind-empty"
	MaskTmpfs       = "tmpfs"
)

// Profile is the versioned runtime profile that tells fusion-supervisor what
// program to run inside a slot and how to isolate, wire, probe, proxy, and
// redact it.
type Profile struct {
	APIVersion         string             `yaml:"apiVersion" json:"apiVersion"`
	Kind               string             `yaml:"kind" json:"kind"`
	Metadata           Metadata           `yaml:"metadata" json:"metadata"`
	Command            []string           `yaml:"command" json:"command"`
	Args               []string           `yaml:"args,omitempty" json:"args,omitempty"`
	OptionalArgs       []OptionalArg      `yaml:"optionalArgs,omitempty" json:"optionalArgs,omitempty"`
	WorkingDir         string             `yaml:"workingDir,omitempty" json:"workingDir,omitempty"`
	Env                map[string]string  `yaml:"env,omitempty" json:"env,omitempty"`
	EnvSecrets         []EnvSecretRef     `yaml:"envSecrets,omitempty" json:"envSecrets,omitempty"`
	Mounts             MountMapping       `yaml:"mounts,omitempty" json:"mounts,omitempty"`
	Tmpfs              []string           `yaml:"tmpfs,omitempty" json:"tmpfs,omitempty"`
	Ingress            IngressSpec        `yaml:"ingress" json:"ingress"`
	Control            *ControlSpec       `yaml:"control,omitempty" json:"control,omitempty"`
	HealthCheck        HealthCheckSpec    `yaml:"healthCheck,omitempty" json:"healthCheck,omitempty"`
	Secrets            SecretDeliverySpec `yaml:"secrets,omitempty" json:"secrets,omitempty"`
	MaskedPaths        []MaskedPath       `yaml:"maskedPaths,omitempty" json:"maskedPaths,omitempty"`
	LogRedaction       []RedactionRule    `yaml:"logRedaction,omitempty" json:"logRedaction,omitempty"`
	Resources          ResourceDefaults   `yaml:"resources,omitempty" json:"resources,omitempty"`
	IdleSuspendSeconds int                `yaml:"idleSuspendSeconds,omitempty" json:"idleSuspendSeconds,omitempty"`

	// SourceDir is the host directory containing the profile file when loaded from disk.
	// Not serialized; exposed to templates as {{.ProfileDir}}.
	SourceDir string `yaml:"-" json:"-"`
}

// Metadata identifies a runtime profile.
type Metadata struct {
	Name        string            `yaml:"name" json:"name"`
	Description string            `yaml:"description,omitempty" json:"description,omitempty"`
	Labels      map[string]string `yaml:"labels,omitempty" json:"labels,omitempty"`
}

// OptionalArg conditionally appends Args when IfExists resolves to an existing host path.
type OptionalArg struct {
	IfExists string   `yaml:"ifExists" json:"ifExists"`
	Args     []string `yaml:"args" json:"args"`
}

// EnvSecretRef injects the in-slot tmpfs path of a declared secret file into an environment variable.
// Plaintext secret values are never placed into environment variables.
type EnvSecretRef struct {
	Name   string `yaml:"name" json:"name"`
	Secret string `yaml:"secret" json:"secret"`
}

// MountMapping maps domain-agnostic southbound mount kinds to concrete in-slot absolute paths.
type MountMapping struct {
	AppHome   string `yaml:"app-home,omitempty" json:"app-home,omitempty"`
	Workspace string `yaml:"workspace,omitempty" json:"workspace,omitempty"`
	Cache     string `yaml:"cache,omitempty" json:"cache,omitempty"`
	Shared    string `yaml:"shared,omitempty" json:"shared,omitempty"`
}

// IngressSpec configures how fusion-supervisor proxies HTTP/WebSocket traffic to a slot.
type IngressSpec struct {
	Type             string `yaml:"type" json:"type"`                                             // unix | tcp | none
	Socket           string `yaml:"socket,omitempty" json:"socket,omitempty"`                     // required when type=unix (under /run/fusion/slot/)
	Port             int    `yaml:"port,omitempty" json:"port,omitempty"`                         // 0 = auto-allocate loopback port when type=tcp
	Auth             string `yaml:"auth,omitempty" json:"auth,omitempty"`                         // none | bearer
	InjectRoleHeader bool   `yaml:"injectRoleHeader,omitempty" json:"injectRoleHeader,omitempty"` // inject X-Fusion-Role header when auth=bearer
}

// ControlSpec configures optional supervisor-to-slot HTTP control endpoints.
type ControlSpec struct {
	Enabled          bool   `yaml:"enabled" json:"enabled"`
	RuntimeStatePath string `yaml:"runtimeStatePath,omitempty" json:"runtimeStatePath,omitempty"` // default /internal/control/runtime-state
	DrainPath        string `yaml:"drainPath,omitempty" json:"drainPath,omitempty"`               // default /internal/control/drain
	ActionPathPrefix string `yaml:"actionPathPrefix,omitempty" json:"actionPathPrefix,omitempty"` // default /internal/control/
	Auth             string `yaml:"auth,omitempty" json:"auth,omitempty"`                         // supervisor | ingress | none
}

// HealthCheckSpec defines how fusion-supervisor waits for a slot to become ready.
type HealthCheckSpec struct {
	Type                    string   `yaml:"type,omitempty" json:"type,omitempty"`                                       // http | socket | exec
	Path                    string   `yaml:"path,omitempty" json:"path,omitempty"`                                       // when type=http
	Method                  string   `yaml:"method,omitempty" json:"method,omitempty"`                                   // default GET
	ExpectedStatus          int      `yaml:"expectedStatus,omitempty" json:"expectedStatus,omitempty"`                   // default 200
	Auth                    string   `yaml:"auth,omitempty" json:"auth,omitempty"`                                       // none | supervisor | ingress
	Command                 []string `yaml:"command,omitempty" json:"command,omitempty"`                                 // when type=exec
	ReadinessTimeoutSeconds int      `yaml:"readinessTimeoutSeconds,omitempty" json:"readinessTimeoutSeconds,omitempty"` // 0 = supervisor default
	IntervalMs              int      `yaml:"intervalMs,omitempty" json:"intervalMs,omitempty"`                           // default 25ms
}

// SecretDeliverySpec defines how per-slot ephemeral secrets are delivered.
type SecretDeliverySpec struct {
	Fd3   *Fd3Spec         `yaml:"fd3,omitempty" json:"fd3,omitempty"`
	Files []SecretFileSpec `yaml:"files,omitempty" json:"files,omitempty"`
}

// Fd3Spec configures one-shot JSON secret delivery over anonymous pipe fd 3.
type Fd3Spec struct {
	Enabled       bool       `yaml:"enabled" json:"enabled"`
	Version       int        `yaml:"version,omitempty" json:"version,omitempty"` // default 1
	Fields        []Fd3Field `yaml:"fields,omitempty" json:"fields,omitempty"`
	IncludeSocket bool       `yaml:"includeSocket,omitempty" json:"includeSocket,omitempty"`
	IncludePort   bool       `yaml:"includePort,omitempty" json:"includePort,omitempty"`
}

// Fd3Field maps a JSON property key in the fd3 payload to a named supervisor secret.
type Fd3Field struct {
	Key    string `yaml:"key" json:"key"`
	Secret string `yaml:"secret" json:"secret"`
}

// SecretFileSpec writes a named secret to a 0600 file inside the slot's tmpfs run directory.
type SecretFileSpec struct {
	Path   string `yaml:"path" json:"path"`     // absolute path under /run/fusion/slot/
	Secret string `yaml:"secret" json:"secret"` // ingressToken | supervisorToken | internalToken
	Mode   string `yaml:"mode,omitempty" json:"mode,omitempty"`
}

// MaskedPath declares a sensitive file or directory masked by fusion-inner-bwrap.
type MaskedPath struct {
	Mount string `yaml:"mount,omitempty" json:"mount,omitempty"` // app-home | workspace | cache | shared | "" (absolute path)
	Path  string `yaml:"path" json:"path"`
	Kind  string `yaml:"kind,omitempty" json:"kind,omitempty"` // ro-bind-empty (default) | tmpfs
}

// ResolvedMask is a concrete in-slot path mask ready for fusion-inner-bwrap.
type ResolvedMask struct {
	Kind   string
	Target string
}

// RedactionRule defines one RE2 regular expression applied to slot stdout/stderr logs.
type RedactionRule struct {
	Name        string `yaml:"name" json:"name"`
	Pattern     string `yaml:"pattern" json:"pattern"`
	Replacement string `yaml:"replacement" json:"replacement"`
}

// ResourceDefaults provides default per-slot resource limits for the profile.
type ResourceDefaults struct {
	MemoryMiB int `yaml:"memoryMiB,omitempty" json:"memoryMiB,omitempty"`
	CPUMilli  int `yaml:"cpuMilli,omitempty" json:"cpuMilli,omitempty"`
	Pids      int `yaml:"pids,omitempty" json:"pids,omitempty"`
	TmpMiB    int `yaml:"tmpMiB,omitempty" json:"tmpMiB,omitempty"`
	HeapMiB   int `yaml:"heapMiB,omitempty" json:"heapMiB,omitempty"`
}
