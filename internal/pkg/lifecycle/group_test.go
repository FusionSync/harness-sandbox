package lifecycle

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

type stubComp struct {
	name     string
	mu       *sync.Mutex
	events   *[]string
	startErr error
	stopErr  error
	liveErr  error
	readyErr error
}

func (s *stubComp) Name() string { return s.name }
func (s *stubComp) Start(context.Context) error {
	s.mu.Lock()
	*s.events = append(*s.events, "start:"+s.name)
	s.mu.Unlock()
	return s.startErr
}
func (s *stubComp) Stop(context.Context) error {
	s.mu.Lock()
	*s.events = append(*s.events, "stop:"+s.name)
	s.mu.Unlock()
	return s.stopErr
}
func (s *stubComp) Live(context.Context) error  { return s.liveErr }
func (s *stubComp) Ready(context.Context) error { return s.readyErr }

func TestGroupOrderAndRollback(t *testing.T) {
	var mu sync.Mutex
	var events []string
	g := NewGroup(WithStopTimeout(time.Second))
	g.Add(&stubComp{name: "a", mu: &mu, events: &events})
	g.Add(&stubComp{name: "b", mu: &mu, events: &events})

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	if err := g.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := []string{"start:a", "start:b", "stop:b", "stop:a"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}

	// Start failure rolls back previously started components.
	events = nil
	g2 := NewGroup(WithStopTimeout(time.Second))
	g2.Add(&stubComp{name: "a", mu: &mu, events: &events})
	g2.Add(&stubComp{name: "b", mu: &mu, events: &events, startErr: errors.New("boom")})
	g2.Add(&stubComp{name: "c", mu: &mu, events: &events})
	if err := g2.Run(context.Background()); err == nil {
		t.Fatalf("expected start error")
	}
	want2 := []string{"start:a", "start:b", "stop:a"}
	if !reflect.DeepEqual(events, want2) {
		t.Fatalf("rollback events = %v, want %v", events, want2)
	}
}
