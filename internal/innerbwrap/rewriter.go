package innerbwrap

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// Additional sentinel errors.
var (
	ErrUnknownMaskKind = errors.New("innerbwrap: unknown mask kind")
	ErrEmptyFilePath   = errors.New("innerbwrap: empty file path must be absolute")
	ErrUnexpandedVar   = errors.New("innerbwrap: unresolved environment variable in mask target")
)

var envVarRefRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

// DefaultRewriter is the standard pure Rewriter implementation.
type DefaultRewriter struct{}

// NewRewriter returns a pure Rewriter implementing the innerbwrap contract.
func NewRewriter() Rewriter {
	return DefaultRewriter{}
}

// Rewrite inserts masking mounts immediately before the LAST "--" in args.
// It never drops or reorders caller arguments and never emits mounts under /proc.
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

// ExpandMasks expands any $VAR or ${VAR} references in mask targets using lookupEnv.
// Unset variables, empty values, or non-absolute targets fail closed with an error.
func ExpandMasks(masks []Mask, lookupEnv func(string) (string, bool)) ([]Mask, error) {
	out := make([]Mask, len(masks))
	for i, m := range masks {
		target := m.Target
		var expandErr error
		target = envVarRefRe.ReplaceAllStringFunc(target, func(match string) string {
			if expandErr != nil {
				return match
			}
			var key string
			if strings.HasPrefix(match, "${") {
				key = match[2 : len(match)-1]
			} else {
				key = match[1:]
			}
			val, ok := lookupEnv(key)
			if !ok || strings.TrimSpace(val) == "" {
				expandErr = fmt.Errorf("%w: %s is not set", ErrUnexpandedVar, key)
				return match
			}
			return filepath.Clean(val)
		})
		if expandErr != nil {
			return nil, expandErr
		}
		if strings.Contains(target, "$") {
			return nil, fmt.Errorf("%w: %q", ErrUnexpandedVar, target)
		}
		if !filepath.IsAbs(target) {
			return nil, fmt.Errorf("%w: %q", ErrRelativePath, target)
		}
		out[i] = Mask{Kind: m.Kind, Target: filepath.Clean(target)}
	}
	return out, nil
}
