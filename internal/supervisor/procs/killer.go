package procs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// OSKiller terminates and kills process trees using process groups and optional cgroup.kill.
type OSKiller struct {
	reaper *OSReaper
}

// NewKiller creates an OSKiller coordinated with an optional OSReaper.
func NewKiller(reaper *OSReaper) *OSKiller {
	return &OSKiller{reaper: reaper}
}

// Terminate sends SIGTERM to the process group and waits up to grace before escalating to SIGKILL.
func (k *OSKiller) Terminate(ctx context.Context, g Group, grace time.Duration) error {
	if g.PGID > 0 {
		_ = syscall.Kill(-g.PGID, syscall.SIGTERM)
	} else if g.PID > 0 {
		_ = syscall.Kill(g.PID, syscall.SIGTERM)
	}

	waitCtx, cancel := context.WithTimeout(ctx, grace)
	err := k.WaitEmpty(waitCtx, g)
	cancel()
	if err == nil {
		return nil
	}

	if killErr := k.Kill(g); killErr != nil {
		return killErr
	}
	return k.WaitEmpty(ctx, g)
}

// Kill immediately terminates all processes in g using cgroup.kill (when available)
// and SIGKILL to the entire process group plus any remaining descendants.
func (k *OSKiller) Kill(g Group) error {
	var errs []error
	if g.CgroupPath != "" {
		killFile := filepath.Join(g.CgroupPath, "cgroup.kill")
		if err := os.WriteFile(killFile, []byte("1"), 0o644); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("procs: cgroup.kill %q: %w", killFile, err))
		}
	}
	if g.PGID > 0 {
		if err := syscall.Kill(-g.PGID, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			errs = append(errs, fmt.Errorf("procs: kill -pgid %d: %w", g.PGID, err))
		}
	}
	if g.PID > 0 {
		// Also kill any descendants that moved to a new session/pgid (e.g., --new-session inside bwrap).
		for _, pid := range findGroupPIDs("/proc", g.PID, g.PGID) {
			if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
				errs = append(errs, err)
			}
		}
		if err := syscall.Kill(g.PID, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			errs = append(errs, fmt.Errorf("procs: kill pid %d: %w", g.PID, err))
		}
	}
	return errors.Join(errs...)
}

// WaitEmpty blocks until every process belonging to g has exited and been reaped, or ctx ends.
func (k *OSKiller) WaitEmpty(ctx context.Context, g Group) error {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		if k.isEmpty(g) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (k *OSKiller) isEmpty(g Group) bool {
	// If no central reaper is active, reap direct zombie child so WaitEmpty doesn't spin.
	if g.PID > 0 && (k.reaper == nil || !k.reaper.IsRunning()) {
		var ws syscall.WaitStatus
		_, _ = syscall.Wait4(g.PID, &ws, syscall.WNOHANG, nil)
	}

	if g.CgroupPath != "" {
		if raw, err := os.ReadFile(filepath.Join(g.CgroupPath, "cgroup.procs")); err == nil {
			if len(strings.TrimSpace(string(raw))) > 0 {
				return false
			}
		}
	}

	pids := findGroupPIDs("/proc", g.PID, g.PGID)
	return len(pids) == 0
}

// findGroupPIDs returns all non-zombie PIDs that are rootPID, in rootPID's descendant tree, or in pgid.
func findGroupPIDs(procRoot string, rootPID, pgid int) []int {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil
	}
	type procInfo struct {
		ppid  int
		pgrp  int
		state byte
	}
	byPID := make(map[int]procInfo, len(entries))
	children := make(map[int][]int)

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		ppid, pgrp, state, ok := readProcStatMinimal(filepath.Join(procRoot, e.Name(), "stat"))
		if !ok {
			continue
		}
		byPID[pid] = procInfo{ppid: ppid, pgrp: pgrp, state: state}
		children[ppid] = append(children[ppid], pid)
	}

	seen := make(map[int]struct{})
	var queue []int
	if rootPID > 0 {
		if _, ok := byPID[rootPID]; ok {
			seen[rootPID] = struct{}{}
			queue = append(queue, rootPID)
		}
	}
	if pgid > 0 {
		for pid, info := range byPID {
			if info.pgrp == pgid {
				if _, ok := seen[pid]; !ok {
					seen[pid] = struct{}{}
					queue = append(queue, pid)
				}
			}
		}
	}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, ch := range children[cur] {
			if _, ok := seen[ch]; !ok {
				seen[ch] = struct{}{}
				queue = append(queue, ch)
			}
		}
	}

	out := make([]int, 0, len(seen))
	for pid := range seen {
		// Zombies that are not our direct children or already exiting are still listed until reaped.
		if info, ok := byPID[pid]; ok && info.state != 'Z' {
			out = append(out, pid)
		} else if ok && pid == rootPID {
			// Wait until rootPID itself is reaped (disappears from /proc).
			out = append(out, pid)
		}
	}
	return out
}

func readProcStatMinimal(path string) (ppid, pgrp int, state byte, ok bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, 0, false
	}
	s := string(raw)
	closeParen := strings.LastIndexByte(s, ')')
	if closeParen < 0 || closeParen+2 >= len(s) {
		return 0, 0, 0, false
	}
	fields := strings.Fields(s[closeParen+2:])
	if len(fields) < 3 {
		return 0, 0, 0, false
	}
	state = fields[0][0]
	ppid, err1 := strconv.Atoi(fields[1])
	pgrp, err2 := strconv.Atoi(fields[2])
	if err1 != nil || err2 != nil {
		return 0, 0, 0, false
	}
	return ppid, pgrp, state, true
}
