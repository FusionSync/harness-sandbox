package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

// Fixed in-sandbox default mount targets.
const (
	DefaultDSHHomeTarget   = "/home/sandbox/.dsh"
	DefaultWorkspaceTarget = "/home/sandbox/workspace"
	DefaultSharedTarget    = "/home/sandbox/clouddrive"
)

// Additional sentinel errors.
var (
	ErrInvalidTarget = errors.New("storage: invalid mount target")
	ErrInvalidSource = errors.New("storage: invalid mount source")
)

// RootResolver validates and resolves mounts strictly under a configured storage root.
type RootResolver struct {
	root     string
	realRoot string
}

// NewResolver creates a Resolver anchored at storageRoot.
func NewResolver(storageRoot string) (*RootResolver, error) {
	if !filepath.IsAbs(storageRoot) {
		return nil, fmt.Errorf("%w: root %q must be absolute", ErrOutsideRoot, storageRoot)
	}
	clean := filepath.Clean(storageRoot)
	realRoot := clean
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		realRoot = resolved
	}
	return &RootResolver{root: clean, realRoot: realRoot}, nil
}

// Resolve maps a wire Mount into a validated MountPlan under the storage root.
func (r *RootResolver) Resolve(sandboxID string, m supervisorv1.Mount) (MountPlan, error) {
	rawSrc := strings.TrimSpace(m.Source)
	if rawSrc == "" {
		return MountPlan{}, fmt.Errorf("%w: empty source for kind %q", ErrInvalidSource, m.Kind)
	}
	if strings.ContainsRune(rawSrc, 0) {
		return MountPlan{}, fmt.Errorf("%w: NUL byte in source", ErrInvalidSource)
	}

	rel := stripMountScheme(rawSrc)
	var candidate string
	if filepath.IsAbs(rel) {
		candidate = filepath.Clean(rel)
	} else {
		candidate = filepath.Join(r.root, rel)
	}

	if !isWithinRoot(r.root, candidate) {
		return MountPlan{}, fmt.Errorf("%w: %q escapes %q", ErrOutsideRoot, m.Source, r.root)
	}

	// Verify existing ancestor path does not escape via symlinks.
	if err := checkSymlinkEscape(r.root, r.realRoot, candidate); err != nil {
		return MountPlan{}, err
	}

	target, err := resolveTarget(m)
	if err != nil {
		return MountPlan{}, err
	}

	return MountPlan{
		Kind:     m.Kind,
		HostPath: candidate,
		Target:   target,
		ReadOnly: m.ReadOnly,
	}, nil
}

// Prepare ensures every resolved host mount directory exists with mode 0700 (zero chown).
func (r *RootResolver) Prepare(ctx context.Context, plans []MountPlan) error {
	for _, p := range plans {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if !isWithinRoot(r.root, p.HostPath) {
			return fmt.Errorf("%w: %q", ErrOutsideRoot, p.HostPath)
		}
		info, err := os.Stat(p.HostPath)
		if err == nil {
			if !info.IsDir() {
				return fmt.Errorf("storage: mount path %q exists and is not a directory", p.HostPath)
			}
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("storage: stat %q: %w", p.HostPath, err)
		}
		if err := os.MkdirAll(p.HostPath, 0o700); err != nil {
			return fmt.Errorf("storage: mkdir %q: %w", p.HostPath, err)
		}
		if err := os.Chmod(p.HostPath, 0o700); err != nil {
			return fmt.Errorf("storage: chmod %q: %w", p.HostPath, err)
		}
	}
	return nil
}

func stripMountScheme(src string) string {
	for _, prefix := range []string{"nfs://", "local://", "file://"} {
		if strings.HasPrefix(src, prefix) {
			rest := strings.TrimPrefix(src, prefix)
			return strings.TrimPrefix(rest, "/")
		}
	}
	return src
}

func resolveTarget(m supervisorv1.Mount) (string, error) {
	var target string
	switch m.Kind {
	case supervisorv1.MountDSHHome:
		target = DefaultDSHHomeTarget
	case supervisorv1.MountWorkspace:
		target = DefaultWorkspaceTarget
	case supervisorv1.MountShared:
		target = strings.TrimSpace(m.Target)
		if target == "" {
			target = DefaultSharedTarget
		}
	default:
		return "", fmt.Errorf("%w: unknown mount kind %q", ErrInvalidTarget, m.Kind)
	}

	if !filepath.IsAbs(target) {
		return "", fmt.Errorf("%w: %q must be absolute", ErrInvalidTarget, target)
	}
	clean := filepath.Clean(target)
	if clean == "/proc" || strings.HasPrefix(clean, "/proc/") {
		return "", fmt.Errorf("%w: %q under /proc is forbidden", ErrInvalidTarget, clean)
	}
	if clean == "/run/harness" || strings.HasPrefix(clean, "/run/harness/") {
		return "", fmt.Errorf("%w: %q under /run/harness is forbidden", ErrInvalidTarget, clean)
	}
	return clean, nil
}

func isWithinRoot(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

func checkSymlinkEscape(root, realRoot, candidate string) error {
	// Refresh realRoot in case root was created after NewResolver.
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		realRoot = resolved
	}
	cur := candidate
	for isWithinRoot(root, cur) {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			if !isWithinRoot(realRoot, resolved) {
				return fmt.Errorf("%w: symlink %q resolves to %q outside %q", ErrOutsideRoot, cur, resolved, realRoot)
			}
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("storage: eval symlinks %q: %w", cur, err)
		}
		if cur == root {
			return nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return nil
		}
		cur = parent
	}
	return nil
}
