package sandbox

import (
	"context"
	"errors"
	"io"

	southboundv1 "github.com/FusionSync/harness-control/pkg/southbound/v1"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/storage"
)

// In-sandbox fixed paths.
const (
	SandboxHome      = "/home/sandbox"
	SandboxDSHHome   = "/home/sandbox/.dsh"
	SandboxWorkspace = "/home/sandbox/workspace"
	SandboxSlotRun   = "/run/harness/slot"
	GatekeeperSocket = "/run/harness/slot/gatekeeper.sock"
	SandboxUID       = 1000
	SandboxGID       = 1000
)

// Errors returned by ArgvBuilder.
var (
	ErrProcOvermount   = errors.New("sandbox: mounts under /proc are forbidden in the outer profile")
	ErrForbiddenFlag   = errors.New("sandbox: forbidden outer bwrap flag")
	ErrSecretInEnv     = errors.New("sandbox: env value looks like a secret; secrets go through fd3 only")
	ErrEnvNotWhitelist = errors.New("sandbox: env key not in whitelist")
)

// ForbiddenOuterFlags must never appear in an outer argv.
var ForbiddenOuterFlags = []string{"--disable-userns"}

// EnvWhitelist is the only env passed to bwrap (no secrets, ever).
var EnvWhitelist = []string{
	"HOME", "DSH_HOME", "PATH", "LANG", "TZ", "NODE_OPTIONS",
	"HARNESS_MODE", "HARNESS_GATEKEEPER_SOCKET", "HARNESS_SLOT",
}

// OuterSpec is the full input of the outer profile.
type OuterSpec struct {
	Slot           int
	Mode           southboundv1.Mode
	Network        southboundv1.NetworkMode
	HostSlotRunDir string              // host path bound to SandboxSlotRun (0700)
	Mounts         []storage.MountPlan // resolved, traversal-checked
	TmpBytes       int64
	HeapMiB        int
	Env            map[string]string // must pass EnvWhitelist
	Patches        []string          // cordis patch files in order: base, overlay, mode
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
