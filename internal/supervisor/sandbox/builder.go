package sandbox

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	southboundv1 "github.com/FusionSync/harness-control/pkg/southbound/v1"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/config"
)

const defaultSandboxPathEnv = "/opt/harness/node/bin:/usr/local/bin:/usr/bin:/bin"

// Builder implements ArgvBuilder as a pure function with zero I/O.
type Builder struct {
	paths config.Paths
}

// NewBuilder constructs an outer bwrap ArgvBuilder using runtime layout paths.
func NewBuilder(paths config.Paths) *Builder {
	return &Builder{paths: paths}
}

// Build validates spec and returns the outer bwrap argv and whitelisted env.
func (b *Builder) Build(spec OuterSpec) (Argv, error) {
	if !filepath.IsAbs(spec.HostSlotRunDir) {
		return Argv{}, fmt.Errorf("sandbox: hostSlotRunDir %q must be absolute", spec.HostSlotRunDir)
	}

	bwrapPath := b.paths.Bwrap
	if bwrapPath == "" {
		bwrapPath = "/usr/bin/bwrap"
	}
	nodeBin := b.paths.NodeBin
	if nodeBin == "" {
		nodeBin = "/opt/harness/node/bin/node"
	}
	dshEntry := b.paths.DSHEntry
	if dshEntry == "" {
		dshEntry = "/opt/harness/dsh/lib/bin.js"
	}

	envMap, envSlice, err := buildWhitelistedEnv(spec)
	if err != nil {
		return Argv{}, err
	}

	for _, m := range spec.Mounts {
		if !filepath.IsAbs(m.HostPath) || !filepath.IsAbs(m.Target) {
			return Argv{}, fmt.Errorf("sandbox: mount paths must be absolute: host=%q target=%q", m.HostPath, m.Target)
		}
		cleanTarget := filepath.Clean(m.Target)
		cleanHost := filepath.Clean(m.HostPath)
		if isProcPath(cleanTarget) || isProcPath(cleanHost) {
			return Argv{}, fmt.Errorf("%w: host=%q target=%q", ErrProcOvermount, cleanHost, cleanTarget)
		}
	}

	args := make([]string, 0, 64)
	args = append(args,
		"--unshare-user",
		"--uid", strconv.Itoa(SandboxUID),
		"--gid", strconv.Itoa(SandboxGID),
		"--unshare-pid",
		"--unshare-ipc",
		"--unshare-uts",
		"--unshare-cgroup-try",
	)
	if spec.Network == southboundv1.NetworkIsolated {
		args = append(args, "--unshare-net")
	}
	args = append(args,
		"--die-with-parent",
		"--new-session",
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
	)
	if spec.TmpBytes > 0 {
		args = append(args, "--size", strconv.FormatInt(spec.TmpBytes, 10))
	}
	args = append(args,
		"--perms", "1777",
		"--tmpfs", "/tmp",
		"--tmpfs", "/run",
		"--bind", filepath.Clean(spec.HostSlotRunDir), SandboxSlotRun,
	)

	// Mask host storage root and custom run dir so --ro-bind / / never exposes
	// sibling slots' workspaces, dsh-home directories, or UDS sockets.
	if sr := filepath.Clean(b.paths.StorageRoot); sr != "" && sr != "." && sr != "/" && !isProcPath(sr) && !isUnder(sr, "/tmp") && !isUnder(sr, "/run") && !isUnder(sr, "/home") {
		args = append(args, "--tmpfs", sr)
	}
	if rd := filepath.Clean(b.paths.RunDir); rd != "" && rd != "." && rd != "/" && !isProcPath(rd) && !isUnder(rd, "/tmp") && !isUnder(rd, "/run") && !isUnder(rd, "/home") {
		args = append(args, "--tmpfs", rd)
	}

	args = append(args, "--tmpfs", "/home")

	for _, m := range spec.Mounts {
		flag := "--bind"
		if m.ReadOnly {
			flag = "--ro-bind"
		}
		args = append(args, flag, filepath.Clean(m.HostPath), filepath.Clean(m.Target))
	}

	args = append(args,
		"--tmpfs", filepath.Join(SandboxHome, ".cache"),
		"--tmpfs", filepath.Join(SandboxHome, ".npm"),
		"--clearenv",
	)

	envKeys := make([]string, 0, len(envMap))
	for k := range envMap {
		envKeys = append(envKeys, k)
	}
	sort.Strings(envKeys)
	for _, k := range envKeys {
		args = append(args, "--setenv", k, envMap[k])
	}

	args = append(args,
		"--chdir", SandboxWorkspace,
		"--",
		nodeBin,
	)
	if spec.HeapMiB > 0 {
		args = append(args, fmt.Sprintf("--max-old-space-size=%d", spec.HeapMiB))
	}
	if b.paths.Bootstrap != "" {
		args = append(args, "--import", b.paths.Bootstrap)
	}
	args = append(args, dshEntry, "web")
	for _, patch := range spec.Patches {
		if strings.TrimSpace(patch) == "" {
			continue
		}
		args = append(args, "--patch", patch)
	}
	args = append(args, "--host", "127.0.0.1", "--port", "0", "--no-open")

	if err := ValidateOuterArgs(args); err != nil {
		return Argv{}, err
	}

	return Argv{
		Path: bwrapPath,
		Args: args,
		Env:  envSlice,
	}, nil
}

// ValidateOuterArgs enforces R10 invariants against a constructed bwrap argument slice.
func ValidateOuterArgs(args []string) error {
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			break
		}
		for _, forbidden := range ForbiddenOuterFlags {
			if tok == forbidden {
				return fmt.Errorf("%w: %s", ErrForbiddenFlag, tok)
			}
		}
		switch tok {
		case "--bind", "--ro-bind", "--bind-try", "--ro-bind-try", "--dev-bind":
			if i+2 < len(args) {
				src := filepath.Clean(args[i+1])
				dst := filepath.Clean(args[i+2])
				if isProcPath(src) || isProcPath(dst) {
					return fmt.Errorf("%w: %s %s %s", ErrProcOvermount, tok, src, dst)
				}
				i += 2
			}
		case "--tmpfs", "--dir", "--symlink":
			if i+1 < len(args) {
				target := filepath.Clean(args[i+1])
				if tok == "--symlink" && i+2 < len(args) {
					target = filepath.Clean(args[i+2])
					i += 2
				} else {
					i++
				}
				if isProcPath(target) {
					return fmt.Errorf("%w: %s %s", ErrProcOvermount, tok, target)
				}
			}
		}
	}
	return nil
}

func isProcPath(p string) bool {
	return p == "/proc" || strings.HasPrefix(p, "/proc/")
}

func isUnder(p, prefix string) bool {
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

func buildWhitelistedEnv(spec OuterSpec) (map[string]string, []string, error) {
	allowed := make(map[string]struct{}, len(EnvWhitelist))
	for _, k := range EnvWhitelist {
		allowed[k] = struct{}{}
	}

	out := map[string]string{
		"HOME":                      SandboxHome,
		"DSH_HOME":                  SandboxDSHHome,
		"PATH":                      defaultSandboxPathEnv,
		"HARNESS_MODE":              string(spec.Mode),
		"HARNESS_GATEKEEPER_SOCKET": GatekeeperSocket,
		"HARNESS_SLOT":              strconv.Itoa(spec.Slot),
	}

	for k, v := range spec.Env {
		if _, ok := allowed[k]; !ok {
			return nil, nil, fmt.Errorf("%w: %q", ErrEnvNotWhitelist, k)
		}
		if looksLikeSecret(v) {
			return nil, nil, fmt.Errorf("%w: key %q", ErrSecretInEnv, k)
		}
		out[k] = v
	}

	keys := make([]string, 0, len(out))
	for k := range out {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	slice := make([]string, 0, len(keys))
	for _, k := range keys {
		slice = append(slice, k+"="+out[k])
	}
	return out, slice, nil
}

func looksLikeSecret(v string) bool {
	lower := strings.ToLower(v)
	for _, marker := range []string{"bearer ", "token=", "dsh-auth-", "cookie:", "secret=", "password="} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
