// Command harness-inner-bwrap is the inner-sandbox masking wrapper injected
// into DSH through the official `runnerCommand` configuration of
// dsh-sandbox-local (Stage 2A, docs/architecture/08 §1.4).
//
// Contract:
//   - argv[1:] is exactly what DSH would pass to bwrap: <profile args> -- <command...>
//   - the wrapper inserts masking mounts (see internal/innerbwrap.DefaultMasks)
//     immediately before the LAST "--" and then execve(2)s the real bwrap;
//   - it never falls back to Landlock and never runs the command unmasked:
//     any failure exits non-zero with a message prefixed "bwrap: " so that
//     DSH's runnerFailureSignatures treat it as a sandbox failure (fail-closed);
//   - it must stay tiny: depends only on internal/innerbwrap and the standard library.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/harness-sandbox/harness-sandbox/internal/innerbwrap"
)

const (
	envRealBwrap  = "HARNESS_REAL_BWRAP"
	envEmptyFile  = "HARNESS_EMPTY_FILE"
	envExtraMasks = "HARNESS_INNER_BWRAP_EXTRA_MASKS"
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

	masks := make([]innerbwrap.Mask, len(innerbwrap.DefaultMasks))
	copy(masks, innerbwrap.DefaultMasks)

	if extra := strings.TrimSpace(os.Getenv(envExtraMasks)); extra != "" {
		for _, entry := range strings.Split(extra, ",") {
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
					return fmt.Errorf("unknown extra mask kind %q", k)
				}
			}
			masks = append(masks, innerbwrap.Mask{Kind: kind, Target: target})
		}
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
