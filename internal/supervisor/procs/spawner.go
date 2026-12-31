package procs

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"syscall"
)

// OSSpawner spawns process trees with Setpgid: true, Pdeathsig: SIGKILL, and ExtraFiles.
type OSSpawner struct{}

// NewSpawner returns an OSSpawner.
func NewSpawner() *OSSpawner {
	return &OSSpawner{}
}

// Spawn starts a new process group. Callers are responsible for closing their
// own copies of ExtraFiles after Spawn returns.
func (OSSpawner) Spawn(ctx context.Context, spec SpawnSpec) (Group, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return Group{}, err
		}
	}
	cmd := exec.Command(spec.Path, spec.Args...)
	cmd.Env = spec.Env
	if spec.Dir != "" {
		cmd.Dir = spec.Dir
	}
	cmd.ExtraFiles = spec.ExtraFiles
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid:   true,
		Pdeathsig: syscall.SIGKILL,
	}

	var stdoutPipe, stderrPipe io.ReadCloser
	var err error
	if spec.Stdout != nil {
		stdoutPipe, err = cmd.StdoutPipe()
		if err != nil {
			return Group{}, fmt.Errorf("procs: stdout pipe: %w", err)
		}
	}
	if spec.Stderr != nil {
		stderrPipe, err = cmd.StderrPipe()
		if err != nil {
			return Group{}, fmt.Errorf("procs: stderr pipe: %w", err)
		}
	}

	if err := cmd.Start(); err != nil {
		return Group{}, fmt.Errorf("procs: start %q: %w", spec.Path, err)
	}

	if stdoutPipe != nil {
		go pumpPipe(stdoutPipe, spec.Stdout)
	}
	if stderrPipe != nil {
		go pumpPipe(stderrPipe, spec.Stderr)
	}

	pid := cmd.Process.Pid
	return Group{
		PID:  pid,
		PGID: pid,
	}, nil
}

func pumpPipe(r io.ReadCloser, cb func([]byte)) {
	defer r.Close()
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			cp := make([]byte, n)
			copy(cp, buf[:n])
			cb(cp)
		}
		if err != nil {
			return
		}
	}
}
