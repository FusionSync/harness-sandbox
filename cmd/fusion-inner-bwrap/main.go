// Command fusion-inner-bwrap is the generic inner-sandbox masking wrapper
// invoked by in-slot tools that launch nested bubblewrap sandboxes.
//
// Contract:
//   - argv[1:] is the caller's bwrap argument list: <bwrap args> -- <command...>
//   - the wrapper inserts baseline masking mounts (internal/innerbwrap.DefaultMasks)
//     plus any profile-configured masks from FUSION_INNER_BWRAP_MASKS (and
//     FUSION_INNER_BWRAP_EXTRA_MASKS) immediately before the LAST "--" and then
//     execve(2)s the real bwrap;
//   - it never falls back to unmasked execution: any failure exits non-zero
//     with a message prefixed "bwrap: " (fail-closed);
//   - it must stay tiny: depends only on internal/innerbwrap and the standard library.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/FusionSync/fusion-supervisor/internal/innerbwrap"
)

const (
	envRealBwrap  = "FUSION_REAL_BWRAP"
	envEmptyFile  = "FUSION_EMPTY_FILE"
	envMasks      = "FUSION_INNER_BWRAP_MASKS"
	envExtraMasks = "FUSION_INNER_BWRAP_EXTRA_MASKS"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "bwrap: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	bwrapPath := os.Getenv(envRealBwrap)
	if bwrapPath == "" {
		bwrapPath = innerbwrap.DefaultBwrapPath
	}
	if err := preventSelfRecursion(bwrapPath); err != nil {
		return err
	}

	emptyFile := os.Getenv(envEmptyFile)
	if emptyFile == "" {
		emptyFile = innerbwrap.DefaultEmptyFile
	}
	if info, err := os.Stat(emptyFile); err != nil {
		return fmt.Errorf("empty mask file %q unavailable: %w", emptyFile, err)
	} else if !info.Mode().IsRegular() {
		return fmt.Errorf("empty mask file %q is not a regular file", emptyFile)
	}

	var masks []innerbwrap.Mask
	seen := make(map[string]bool)
	addMask := func(m innerbwrap.Mask) {
		key := string(m.Kind) + ":" + m.Target
		if !seen[key] {
			seen[key] = true
			masks = append(masks, m)
		}
	}

	// Profile-supplied masks first, followed by baseline DefaultMasks (/run/fusion).
	for _, envKey := range []string{envMasks, envExtraMasks} {
		raw := strings.TrimSpace(os.Getenv(envKey))
		if raw == "" {
			continue
		}
		for _, entry := range strings.Split(raw, ",") {
			entry = strings.TrimSpace(entry)
			if entry == "" {
				continue
			}
			kind := innerbwrap.MaskTmpfs
			target := entry
			if k, t, ok := strings.Cut(entry, ":"); ok {
				switch k {
				case "tmpfs":
					kind = innerbwrap.MaskTmpfs
					target = t
				case "ro-bind-empty", "file":
					kind = innerbwrap.MaskROBindEmpty
					target = t
				default:
					return fmt.Errorf("unknown mask kind %q", k)
				}
			}
			addMask(innerbwrap.Mask{Kind: kind, Target: target})
		}
	}
	for _, m := range innerbwrap.DefaultMasks {
		addMask(m)
	}

	expanded, err := innerbwrap.ExpandMasks(masks, os.LookupEnv)
	if err != nil {
		return err
	}

	rw := innerbwrap.NewRewriter()
	rewritten, err := rw.Rewrite(args, innerbwrap.Plan{
		BwrapPath: bwrapPath,
		EmptyFile: emptyFile,
		Masks:     expanded,
	})
	if err != nil {
		return err
	}

	argv := make([]string, 0, len(rewritten)+1)
	argv = append(argv, bwrapPath)
	argv = append(argv, rewritten...)

	return syscall.Exec(bwrapPath, argv, os.Environ())
}

func preventSelfRecursion(target string) error {
	if !filepath.IsAbs(target) {
		return fmt.Errorf("real bwrap path %q must be absolute", target)
	}
	targetInfo, err := os.Stat(target)
	if err != nil {
		return fmt.Errorf("stat real bwrap %q: %w", target, err)
	}
	if targetInfo.IsDir() {
		return fmt.Errorf("real bwrap %q is a directory", target)
	}

	selfPath, err := os.Executable()
	if err == nil {
		if selfInfo, statErr := os.Stat(selfPath); statErr == nil && os.SameFile(selfInfo, targetInfo) {
			return fmt.Errorf("refusing self-recursion: target %q resolves to wrapper binary", target)
		}
		selfReal, err1 := filepath.EvalSymlinks(selfPath)
		targetReal, err2 := filepath.EvalSymlinks(target)
		if err1 == nil && err2 == nil && selfReal == targetReal {
			return fmt.Errorf("refusing self-recursion: %q == %q", targetReal, selfReal)
		}
	}
	return nil
}
