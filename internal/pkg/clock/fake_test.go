package clock

import (
	"testing"
	"time"
)

func TestFakeClock(t *testing.T) {
	start := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	fc := NewFake(start)

	afterCh := fc.After(10 * time.Second)
	tk := fc.NewTicker(5 * time.Second)
	defer tk.Stop()

	fc.Advance(4 * time.Second)
	select {
	case <-afterCh:
		t.Fatal("After fired early")
	case <-tk.C():
		t.Fatal("Ticker fired early")
	default:
	}

	fc.Advance(2 * time.Second) // +6s
	select {
	case got := <-tk.C():
		if !got.Equal(start.Add(5 * time.Second)) {
			t.Fatalf("tick = %v", got)
		}
	default:
		t.Fatal("Ticker did not fire at +6s")
	}

	fc.Advance(5 * time.Second) // +11s
	select {
	case <-afterCh:
	default:
		t.Fatal("After did not fire at +11s")
	}
}
