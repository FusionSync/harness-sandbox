package resources

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	southboundv1 "github.com/FusionSync/harness-control/pkg/southbound/v1"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/probe"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/procs"
)

func writeFakeProc(t *testing.T, root string, pid, ppid, pgrp int, pssKB int, ticks int) {
	t.Helper()
	dir := filepath.Join(root, filepath.Join(strconvItoa(pid)))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	stat := strconvItoa(pid) + " (node worker) S " + strconvItoa(ppid) + " " + strconvItoa(pgrp) +
		" 1 0 -1 0 0 0 0 0 " + strconvItoa(ticks) + " 0 0 0 20 0 1 0 100\n"
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o644); err != nil {
		t.Fatal(err)
	}
	smaps := "Rss: " + strconvItoa(pssKB) + " kB\nPss: " + strconvItoa(pssKB) + " kB\n"
	if err := os.WriteFile(filepath.Join(dir, "smaps_rollup"), []byte(smaps), 0o644); err != nil {
		t.Fatal(err)
	}
}

func strconvItoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func TestWatchdogMemoryAndPidsBreach(t *testing.T) {
	fakeProc := t.TempDir()
	// Root pid 100 with two children 101, 102 (total 3 pids, 30 MiB PSS, 250 ticks = 2.5s CPU).
	writeFakeProc(t, fakeProc, 100, 1, 100, 10*1024, 100)
	writeFakeProc(t, fakeProc, 101, 100, 100, 10*1024, 100)
	writeFakeProc(t, fakeProc, 102, 100, 100, 10*1024, 50)
	// Unrelated neighbor slot pid 200.
	writeFakeProc(t, fakeProc, 200, 1, 200, 500*1024, 999)

	fc := clock.NewFake(time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC))
	mgr := NewManager(probe.TierR2, WithProcRoot(fakeProc), WithClock(fc))

	ctx := context.Background()
	if err := mgr.Apply(ctx, 0, procs.Group{PID: 100, PGID: 100}, southboundv1.Limits{
		MemoryMiB: 20, // 30 MiB > 20 MiB -> BreachMemory
		Pids:      2,  // 3 > 2 -> BreachPids
	}); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	u, err := mgr.Usage(ctx, 0)
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if u.Pids != 3 {
		t.Fatalf("Pids = %d, want 3", u.Pids)
	}
	if u.MemoryBytes != 30*1024*1024 {
		t.Fatalf("MemoryBytes = %d, want %d", u.MemoryBytes, 30*1024*1024)
	}
	if u.CPU != 2500*time.Millisecond {
		t.Fatalf("CPU = %v, want 2.5s", u.CPU)
	}

	mgr.ScanOnce(ctx)
	gotKinds := map[BreachKind]bool{}
	for i := 0; i < 2; i++ {
		select {
		case b := <-mgr.Breaches():
			if b.Slot != 0 {
				t.Fatalf("breach slot = %d", b.Slot)
			}
			gotKinds[b.Kind] = true
		default:
			t.Fatalf("expected breach #%d", i+1)
		}
	}
	if !gotKinds[BreachMemory] || !gotKinds[BreachPids] {
		t.Fatalf("missing breach kinds: %+v", gotKinds)
	}
}
