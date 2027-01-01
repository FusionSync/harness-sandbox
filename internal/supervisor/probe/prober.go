package probe

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	southboundv1 "github.com/FusionSync/harness-control/pkg/southbound/v1"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/config"
)

const (
	// Linux syscall number for landlock_create_ruleset (same on amd64 and arm64).
	sysLandlockCreateRuleset   = 444
	landlockCreateRulesetVerFl = 1
)

// CmdRunner executes probe commands (injectable for tests).
type CmdRunner func(ctx context.Context, name string, args ...string) (string, error)

// SystemProber implements Prober against the local Linux environment.
type SystemProber struct {
	cfg            config.Config
	runCmd         CmdRunner
	cgroupRoot     string
	kernelFile     string
	landlockProbe  func() int
	unprivUserNSFn func() bool
}

// NewProber creates a startup capability Prober for cfg.
func NewProber(cfg config.Config) *SystemProber {
	return &SystemProber{
		cfg:        cfg,
		runCmd:     defaultCmdRunner,
		cgroupRoot: "/sys/fs/cgroup",
		kernelFile: "/proc/sys/kernel/osrelease",
		landlockProbe: func() int {
			return probeLandlockSyscall()
		},
		unprivUserNSFn: detectHostUsersFalse,
	}
}

// Probe executes all capability probes once and derives isolation level and resource tier.
func (p *SystemProber) Probe(ctx context.Context) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var caps Capabilities

	if raw, err := os.ReadFile(p.kernelFile); err == nil {
		caps.KernelRelease = strings.TrimSpace(string(raw))
	}

	bwrap := p.cfg.Paths.Bwrap
	if bwrap == "" {
		bwrap = "/usr/bin/bwrap"
	}

	if out, err := p.runCmd(ctx, bwrap, "--version"); err == nil {
		caps.BwrapVersion = strings.TrimSpace(out)
	}

	// 1. UserNS probe
	if _, err := p.runCmd(ctx, bwrap, "--unshare-user", "--ro-bind", "/", "/", "--", "/bin/true"); err == nil {
		caps.UserNS = true
	}

	// 2. Fresh /proc + pid ns probe
	if caps.UserNS {
		if _, err := p.runCmd(ctx, bwrap,
			"--unshare-user", "--uid", "1000", "--gid", "1000",
			"--unshare-pid", "--proc", "/proc", "--ro-bind", "/", "/", "--", "/bin/true",
		); err == nil {
			caps.FreshProc = true
		}
	}

	// 3. Nested bwrap probe (outer profile invoking inner DSH-like bwrap profile)
	if caps.FreshProc {
		if _, err := p.runCmd(ctx, bwrap,
			"--unshare-user", "--uid", "1000", "--gid", "1000",
			"--unshare-pid", "--unshare-ipc", "--unshare-uts",
			"--die-with-parent", "--new-session",
			"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp",
			"--",
			bwrap, "--ro-bind", "/", "/", "--dev", "/dev", "--unshare-pid", "--proc", "/proc", "--die-with-parent",
			"--", "/bin/true",
		); err == nil {
			caps.NestedBwrap = true
		}
	}

	// 4. Cgroup v2 writability probe
	caps.CgroupWritable = probeCgroupWritable(p.cgroupRoot)

	// 5. Landlock ABI probe (syscall or landlock-run --probe)
	if p.landlockProbe != nil {
		caps.LandlockABI = p.landlockProbe()
	}
	if caps.LandlockABI == 0 {
		if out, err := p.runCmd(ctx, "landlock-run", "--probe"); err == nil {
			caps.LandlockABI = parsePositiveInt(out, 1)
		}
	}

	// 6. Pasta probe
	pasta := p.cfg.Paths.Pasta
	if pasta == "" {
		pasta = "pasta"
	}
	if _, err := p.runCmd(ctx, pasta, "--version"); err == nil {
		caps.Pasta = true
	}

	return Derive(p.cfg, caps, p.unprivUserNSFn != nil && p.unprivUserNSFn()), nil
}

// Derive turns raw Capabilities + Config into the frozen Result policy.
func Derive(cfg config.Config, caps Capabilities, hostUsersFalse bool) Result {
	res := Result{
		Caps:           caps,
		NetnsAvailable: caps.Pasta,
	}

	if !caps.UserNS {
		res.Reasons = append(res.Reasons, "unprivileged user namespaces unavailable (bwrap --unshare-user failed)")
	}
	if !caps.FreshProc {
		res.Reasons = append(res.Reasons, "fresh --proc /proc mount inside userns unavailable (check masked /proc or AppArmor/seccomp)")
	}
	if !caps.NestedBwrap {
		res.Reasons = append(res.Reasons, "nested bwrap inside outer profile failed")
	}

	if caps.UserNS && caps.FreshProc && caps.NestedBwrap {
		if caps.CgroupWritable {
			res.Tier = TierR1
			if hostUsersFalse {
				res.Level = southboundv1.IsolationL0
			} else {
				res.Level = southboundv1.IsolationL1Plus
			}
		} else {
			res.Tier = TierR2
			if hostUsersFalse {
				res.Level = southboundv1.IsolationL0
			} else {
				res.Level = southboundv1.IsolationL1
			}
		}
		res.AllowedModes = []southboundv1.Mode{
			southboundv1.ModeCloudHost,
			southboundv1.ModeAutonomousAgent,
		}
		return res
	}

	// Bwrap isolation requirements unmet.
	if cfg.AllowLandlockFallback && caps.LandlockABI > 0 {
		res.Level = southboundv1.IsolationL3
		res.Tier = TierR2
		// Autonomous agent is ALWAYS fail-closed without bwrap.
		res.AllowedModes = []southboundv1.Mode{southboundv1.ModeCloudHost}
		res.Reasons = append(res.Reasons, "running in L3 landlock emergency fallback; autonomous_agent is rejected")
		return res
	}

	// Complete fail-closed.
	res.Level = southboundv1.IsolationL3
	res.Tier = TierR3
	res.AllowedModes = nil
	if !cfg.AllowLandlockFallback {
		res.Reasons = append(res.Reasons, "bwrap isolation unavailable and ALLOW_LANDLOCK_FALLBACK is false (fail-closed)")
	} else {
		res.Reasons = append(res.Reasons, "landlock fallback requested but Landlock ABI unavailable")
	}
	return res
}

// IsModeAllowed reports whether Result permits running mode m.
func IsModeAllowed(r Result, m southboundv1.Mode) bool {
	for _, allowed := range r.AllowedModes {
		if allowed == m {
			return true
		}
	}
	return false
}

// Ready reports whether the probe result permits serving the configured default mode.
func Ready(r Result, defaultMode southboundv1.Mode) bool {
	return IsModeAllowed(r, defaultMode)
}

func defaultCmdRunner(ctx context.Context, name string, args ...string) (string, error) {
	tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tctx, name, args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func probeCgroupWritable(root string) bool {
	if _, err := os.Stat(filepath.Join(root, "cgroup.controllers")); err != nil {
		return false
	}
	probeDir := filepath.Join(root, fmt.Sprintf(".harness-probe-%d", os.Getpid()))
	if err := os.Mkdir(probeDir, 0o755); err != nil {
		return false
	}
	_ = os.Remove(probeDir)
	return true
}

func probeLandlockSyscall() int {
	r1, _, errno := syscall.Syscall(sysLandlockCreateRuleset, 0, 0, landlockCreateRulesetVerFl)
	if errno != 0 {
		return 0
	}
	return int(r1)
}

func detectHostUsersFalse() bool {
	raw, err := os.ReadFile("/proc/self/uid_map")
	if err != nil {
		return false
	}
	fields := strings.Fields(string(raw))
	// In hostUsers:false (non-init userns), outside UID start is non-zero.
	if len(fields) >= 2 && fields[0] == "0" && fields[1] != "0" {
		return true
	}
	return false
}

func parsePositiveInt(s string, fallback int) int {
	for _, tok := range strings.Fields(s) {
		if v, err := strconv.Atoi(tok); err == nil && v > 0 {
			return v
		}
	}
	return fallback
}
