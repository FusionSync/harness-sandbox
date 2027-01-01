package sandbox

import (
	"context"
	"errors"
	"io"

	southboundv1 "github.com/FusionSync/fusion-control/pkg/southbound/v1"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/storage"
)

// In-sandbox fixed paths.
const (
	SandboxHome      = "/home/sandbox"
	SandboxAppHome   = "/home/sandbox/.app"
	SandboxWorkspace = "/home/sandbox/workspace"
	SandboxSlotRun   = "/run/fusion/slot"
	SandboxUID       = 1000
	SandboxGID       = 1000
)

// Errors returned by ArgvBuilder.
var (
	ErrProcOvermount   = errors.New("sandbox: mounts under /proc are forbidden in the outer profile")
	ErrForbiddenFlag   = errors.New("sandbox: forbidden outer bwrap flag")
	ErrSecretInEnv     = errors.New("sandbox: env value looks like a secret; secrets go through fd3 or tmpfs secret files only")
	ErrEnvNotWhitelist = errors.New("sandbox: env key not in whitelist")
	ErrEmptyCommand    = errors.New("sandbox: outer spec command must not be empty")
)

// ForbiddenOuterFlags must never appear in an outer argv.
var ForbiddenOuterFlags = []string{"--disable-userns"}

// EnvWhitelist is the baseline domain-agnostic env whitelist passed to bwrap.
// Runtime profiles may explicitly declare additional non-secret env keys via
// OuterSpec.AllowedEnvKeys.
var EnvWhitelist = []string{
	"HOME", "PATH", "LANG", "TZ", "NODE_OPTIONS",
	"FUSION_MODE", "FUSION_SLOT", "FUSION_PROFILE",
	"FUSION_INGRESS_SOCKET", "FUSION_INGRESS_PORT",
	"FUSION_INNER_BWRAP_MASKS", "FUSION_EMPTY_FILE",
}

// OuterSpec is the full input for building an outer bwrap command from a runtime profile.
type OuterSpec struct {
	Slot           int
	Profile        string
	Mode           southboundv1.Mode
	Network        southboundv1.NetworkMode
	HostSlotRunDir string              // host path bound to SandboxSlotRun (0700)
	Mounts         []storage.MountPlan // resolved, traversal-checked
	Tmpfs          []string            // optional extra tmpfs paths inside the slot
	TmpBytes       int64
	WorkingDir     string            // in-slot --chdir target (default SandboxWorkspace)
	Command        []string          // entry binary + rendered arguments from runtime profile
	Env            map[string]string // must pass baseline EnvWhitelist or AllowedEnvKeys
	AllowedEnvKeys []string          // additional env keys declared by the runtime profile
}

// Argv is the builder output.
type Argv struct {
	Path string   // bwrap executable
	Args []string // full argument list after Path
	Env  []string // KEY=VALUE, whitelist only
}

// ArgvBuilder builds the outer profile. Pure; no I/O.
type ArgvBuilder interface {
	Build(spec OuterSpec) (Argv, error)
}

// EgressPolicy restricts outbound traffic of an isolated slot.
type EgressPolicy struct {
	// DenyCIDRs default: 169.254.169.254/32 (cloud metadata) and the K8s API service CIDR.
	DenyCIDRs []string
}

// NetnsProvider attaches a user-mode network (pasta) to a slot's netns.
type NetnsProvider interface {
	Available() bool
	Attach(ctx context.Context, slotPID int, policy EgressPolicy) (io.Closer, error)
}
