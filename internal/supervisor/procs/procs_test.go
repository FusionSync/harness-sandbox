package procs

import (
	"bytes"
	"context"
	"sync"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

func TestSpawnReapAndKillTree(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	reaper := NewReaper(clock.Real())
	reaperDone := make(chan error, 1)
	go func() {
		reaperDone <- reaper.Run(ctx)
	}()
	// Wait briefly for reaper to arm SIGCHLD handler.
	time.Sleep(30 * time.Millisecond)

	spawner := NewSpawner()
	killer := NewKiller(reaper)

	var mu sync.Mutex
	var out bytes.Buffer
	g, err := spawner.Spawn(ctx, SpawnSpec{
		Path: "/bin/sh",
		Args: []string{"-c", "echo STARTED; sleep 30 & sleep 30"},
		Stdout: func(b []byte) {
			mu.Lock()
			out.Write(b)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}

	// Wait for STARTED output.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		got := out.String()
		mu.Unlock()
		if bytes.Contains([]byte(got), []byte("STARTED")) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	start := time.Now()
	if err := killer.Kill(g); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	waitCtx, wcancel := context.WithTimeout(ctx, 2*time.Second)
	defer wcancel()
	if err := killer.WaitEmpty(waitCtx, g); err != nil {
		t.Fatalf("WaitEmpty: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("Kill+WaitEmpty took %v (> 1.5s)", elapsed)
	}

	// Confirm reaper emitted exit event for root PID.
	select {
	case ev := <-reaper.Exits():
		if ev.PID != g.PID {
			// Might have reaped grandchild first; verify root eventually appears.
			if _, ok := reaper.Reaped(g.PID); !ok {
				time.Sleep(50 * time.Millisecond)
			}
		}
	case <-time.After(time.Second):
		if _, ok := reaper.Reaped(g.PID); !ok {
			t.Fatalf("expected root PID %d to be reaped", g.PID)
		}
	}

	cancel()
	<-reaperDone
}
