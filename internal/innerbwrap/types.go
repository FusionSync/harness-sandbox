package innerbwrap

import "errors"

// MaskKind is the bwrap mechanism used to hide a path.
type MaskKind string

const (
	// MaskROBindEmpty binds an empty regular file read-only over a file
	// (reads return empty content). Uses Plan.EmptyFile as the source.
	MaskROBindEmpty MaskKind = "ro-bind-empty"
	// MaskTmpfs mounts an empty tmpfs over a directory.
	MaskTmpfs MaskKind = "tmpfs"
)

// Mask hides one path from the inner sandbox. Target may reference environment
// variables ($VAR or ${VAR}), expanded by ExpandMasks before calling Rewrite.
type Mask struct {
	Kind   MaskKind
	Target string
}

// Plan is the full input of a rewrite.
type Plan struct {
	// BwrapPath is the real bwrap executable to exec (default /usr/bin/bwrap).
	BwrapPath string
	// EmptyFile is a 0-byte regular file (default /opt/fusion/empty).
	EmptyFile string
	// Masks are inserted in order before the last "--".
	Masks []Mask
}

// Default paths of the runtime layout (/opt/fusion).
const (
	DefaultBwrapPath = "/usr/bin/bwrap"
	DefaultEmptyFile = "/opt/fusion/empty"
)

// DefaultMasks is the domain-agnostic baseline mask set applied by every
// fusion-inner-bwrap invocation. Application-specific sensitive file masks are
// supplied by the active runtime profile via FUSION_INNER_BWRAP_MASKS.
var DefaultMasks = []Mask{
	{Kind: MaskTmpfs, Target: "/run/fusion"},
}

// Errors returned by Rewriter implementations.
var (
	ErrNoSeparator  = errors.New("innerbwrap: argv has no \"--\" separator")
	ErrProcTarget   = errors.New("innerbwrap: mask target under /proc is forbidden")
	ErrRelativePath = errors.New("innerbwrap: mask target must be absolute after expansion")
)

// Rewriter rewrites a caller-produced bwrap argv (argv[0] excluded).
type Rewriter interface {
	// Rewrite returns the new argument list (without the bwrap path) with
	// masks inserted before the last "--".
	Rewrite(args []string, p Plan) ([]string, error)
}
