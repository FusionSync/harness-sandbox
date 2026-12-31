package procs

import (
	"context"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

const prSetChildSubreaper = 36

// OSReaper sets PR_SET_CHILD_SUBREAPER and reaps all exited children via wait4(-1, WNOHANG).
type OSReaper struct {
	clk     clock.Clock
	exits   chan ExitEvent
	running atomic.Bool

	mu     sync.Mutex
	reaped map[int]ExitEvent
}

// NewReaper creates a new OSReaper.
func NewReaper(clk clock.Clock) *OSReaper {
	if clk == nil {
		clk = clock.Real()
	}
	return &OSReaper{
		clk:    clk,
		exits:  make(chan ExitEvent, 128),
		reaped: make(map[int]ExitEvent),
	}
}

// Exits returns the channel publishing reaped child ExitEvents.
func (r *OSReaper) Exits() <-chan ExitEvent {
	return r.exits
}

// IsRunning reports whether Run is currently active.
func (r *OSReaper) IsRunning() bool {
	return r.running.Load()
}

// Reaped reports whether pid has already been reaped by this reaper.
func (r *OSReaper) Reaped(pid int) (ExitEvent, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ev, ok := r.reaped[pid]
	return ev, ok
}

// Run becomes a child subreaper and drains SIGCHLD until ctx is cancelled.
func (r *OSReaper) Run(ctx context.Context) error {
	// Best-effort PR_SET_CHILD_SUBREAPER; on Linux this succeeds for unprivileged users too.
	_, _, _ = syscall.Syscall(syscall.SYS_PRCTL, prSetChildSubreaper, 1, 0)

	sigCh := make(chan os.Signal, 32)
	signal.Notify(sigCh, syscall.SIGCHLD)
	defer signal.Stop(sigCh)

	r.running.Store(true)
	defer r.running.Store(false)

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		r.reapAll()
		select {
		case <-ctx.Done():
			r.reapAll()
			return nil
		case <-sigCh:
		case <-ticker.C:
		}
	}
}

func (r *OSReaper) reapAll() {
	for {
		var ws syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &ws, syscall.WNOHANG, nil)
		if pid <= 0 || err != nil {
			return
		}
		ev := ExitEvent{
			PID: pid,
			At:  r.clk.Now(),
		}
		if ws.Exited() {
			ev.ExitCode = ws.ExitStatus()
		}
		if ws.Signaled() {
			ev.Signal = ws.Signal()
			ev.ExitCode = 128 + int(ws.Signal())
		}
		r.mu.Lock()
		r.reaped[pid] = ev
		r.mu.Unlock()

		select {
		case r.exits <- ev:
		default:
		}
	}
}
