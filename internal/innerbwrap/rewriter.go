package innerbwrap

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Additional sentinel errors.
var (
	ErrUnknownMaskKind = errors.New("innerbwrap: unknown mask kind")
	ErrEmptyFilePath   = errors.New("innerbwrap: empty file path must be absolute")
	ErrUnexpandedVar   = errors.New("innerbwrap: unresolved environment variable in mask target")
)

// DefaultRewriter is the standard pure Rewriter implementation.
type DefaultRewriter struct{}

// NewRewriter returns a pure Rewriter implementing the innerbwrap contract.
func NewRewriter() Rewriter {
	return DefaultRewriter{}
}

// Rewrite inserts masking mounts immediately before the LAST "--" in args.
// It never drops or reorders DSH's own arguments and never emits mounts under /proc.
func (DefaultRewriter) Rewrite(args []string, p Plan) ([]string, error) {
	sepIdx := -1
	for i := len(args) - 1; i >= 0; i-- {
		if args[i] == "--" {
			sepIdx = i
			break
		}
	}
	if sepIdx < 0 {
		return nil, ErrNoSeparator
	}

	emptyFile := p.EmptyFile
	if emptyFile == "" {
		emptyFile = DefaultEmptyFile
	}
	if !filepath.IsAbs(emptyFile) {
		return nil, fmt.Errorf("%w: %q", ErrEmptyFilePath, emptyFile)
	}
	cleanEmpty := filepath.Clean(emptyFile)

	injected := make([]string, 0, len(p.Masks)*3)
	for _, m := range p.Masks {
		if strings.Contains(m.Target, "$") {
			return nil, fmt.Errorf("%w: %q", ErrUnexpandedVar, m.Target)
		}
		if !filepath.IsAbs(m.Target) {
			return nil, fmt.Errorf("%w: %q", ErrRelativePath, m.Target)
		}
		cleanTarget := filepath.Clean(m.Target)
		if cleanTarget == "/proc" || strings.HasPrefix(cleanTarget, "/proc/") {
			return nil, fmt.Errorf("%w: %q", ErrProcTarget, cleanTarget)
		}

		switch m.Kind {
		case MaskROBindEmpty:
			injected = append(injected, "--ro-bind", cleanEmpty, cleanTarget)
		case MaskTmpfs:
			injected = append(injected, "--tmpfs", cleanTarget)
		default:
			return nil, fmt.Errorf("%w: %q", ErrUnknownMaskKind, m.Kind)
		}
	}

	out := make([]string, 0, len(args)+len(injected))
	out = append(out, args[:sepIdx]...)
	out = append(out, injected...)
	out = append(out, args[sepIdx:]...)
	return out, nil
}

// ExpandMasks expands $DSH_HOME references in mask targets using lookupEnv.
// If $DSH_HOME is referenced and unset, it falls back to $HOME/.dsh when $HOME
// is absolute; otherwise it returns an error (fail-closed).
func ExpandMasks(masks []Mask, lookupEnv func(string) (string, bool)) ([]Mask, error) {
	out := make([]Mask, len(masks))
	for i, m := range masks {
		target := m.Target
		if strings.Contains(target, "$DSH_HOME") {
			dshHome, ok := lookupEnv("DSH_HOME")
			if !ok || dshHome == "" {
				home, hok := lookupEnv("HOME")
				if !hok || home == "" || !filepath.IsAbs(home) {
					return nil, fmt.Errorf("%w: DSH_HOME is not set", ErrUnexpandedVar)
				}
				dshHome = filepath.Join(home, ".dsh")
			}
			if !filepath.IsAbs(dshHome) {
				return nil, fmt.Errorf("%w: DSH_HOME=%q", ErrRelativePath, dshHome)
			}
			target = strings.ReplaceAll(target, "$DSH_HOME", filepath.Clean(dshHome))
		}
		out[i] = Mask{Kind: m.Kind, Target: target}
	}
	return out, nil
}
