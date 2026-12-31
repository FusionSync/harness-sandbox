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

// Mask hides one path from the inner sandbox. Target may contain $DSH_HOME,
// expanded by the binary from its environment before calling Rewrite.
type Mask struct {
	Kind   MaskKind
	Target string
}

// Plan is the full input of a rewrite.
type Plan struct {
	// BwrapPath is the real bwrap executable to exec (default /usr/bin/bwrap).
	BwrapPath string
	// EmptyFile is a 0-byte regular file (default /opt/harness/empty).
	EmptyFile string
	// Masks are inserted in order before the last "--".
	Masks []Mask
}

// Default paths of the runtime layout (/opt/harness, docs/architecture/08 §3.3).
const (
	DefaultBwrapPath = "/usr/bin/bwrap"
	DefaultEmptyFile = "/opt/harness/empty"
)

// DefaultMasks is the frozen minimum mask set. Stage 2A may append the
// headless-control credential storage domain once its path is fixed.
var DefaultMasks = []Mask{
	{Kind: MaskROBindEmpty, Target: "$DSH_HOME/.credentials.yaml"},
	{Kind: MaskTmpfs, Target: "/run/harness"},
}

// Errors returned by Rewriter implementations.
var (
	ErrNoSeparator  = errors.New("innerbwrap: argv has no \"--\" separator")
	ErrProcTarget   = errors.New("innerbwrap: mask target under /proc is forbidden")
	ErrRelativePath = errors.New("innerbwrap: mask target must be absolute after expansion")
)

// Rewriter rewrites a DSH-produced bwrap argv (argv[0] excluded).
type Rewriter interface {
	// Rewrite returns the new argument list (without the bwrap path) with
	// masks inserted before the last "--".
	Rewrite(args []string, p Plan) ([]string, error)
}
