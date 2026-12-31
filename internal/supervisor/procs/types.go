package procs

import (
	"context"
	"os"
	"syscall"
	"time"
)

// SpawnSpec describes one process to start.
type SpawnSpec struct {
	Path       string
	Args       []string
	Env        []string
	Dir        string
	ExtraFiles []*os.File   // ExtraFiles[0] becomes fd 3 (secret pipe read end)
	Stdout     func([]byte) // receives raw chunks; caller wraps with logredact
	Stderr     func([]byte)
}

// Group identifies a spawned process tree.
type Group struct {
	PID        int
	PGID       int
	CgroupPath string // empty when tier != R1
}

// ExitEvent reports a reaped child.
type ExitEvent struct {
	PID      int
	ExitCode int
	Signal   syscall.Signal
	At       time.Time
}

// Spawner starts process trees (Setpgid: true, Pdeathsig: SIGKILL).
type Spawner interface {
	Spawn(ctx context.Context, spec SpawnSpec) (Group, error)
}

// Reaper runs the PID-1 SIGCHLD/wait4 loop and publishes exits.
type Reaper interface {
	Run(ctx context.Context) error
	Exits() <-chan ExitEvent
}

// Killer stops process trees.
type Killer interface {
	// Terminate sends SIGTERM to the group and waits up to grace, then SIGKILL.
	Terminate(ctx context.Context, g Group, grace time.Duration) error
	// Kill immediately kills the group (and writes cgroup.kill when available).
	Kill(g Group) error
	// WaitEmpty blocks until the slot PID namespace is empty or ctx is done.
	WaitEmpty(ctx context.Context, g Group) error
}
