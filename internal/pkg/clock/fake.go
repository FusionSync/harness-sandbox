package clock

import (
	"sync"
	"time"
)

// Fake is a deterministic, thread-safe Clock for tests.
type Fake struct {
	mu      sync.Mutex
	now     time.Time
	timers  []*fakeTimer
	tickers []*fakeTicker
}

type fakeTimer struct {
	at   time.Time
	ch   chan time.Time
	done bool
}

type fakeTicker struct {
	parent  *Fake
	period  time.Duration
	next    time.Time
	ch      chan time.Time
	stopped bool
}

// NewFake creates a Fake clock starting at start.
func NewFake(start time.Time) *Fake {
	return &Fake{now: start}
}

// Now returns the current fake time.
func (f *Fake) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

// After returns a channel that fires when the fake clock advances by at least d.
func (f *Fake) After(d time.Duration) <-chan time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch := make(chan time.Time, 1)
	if d <= 0 {
		ch <- f.now
		return ch
	}
	f.timers = append(f.timers, &fakeTimer{
		at: f.now.Add(d),
		ch: ch,
	})
	return ch
}

// NewTicker creates a fake ticker firing every d when Advance/Set progresses time.
func (f *Fake) NewTicker(d time.Duration) Ticker {
	if d <= 0 {
		panic("clock: non-positive interval for NewTicker")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	tk := &fakeTicker{
		parent: f,
		period: d,
		next:   f.now.Add(d),
		ch:     make(chan time.Time, 1),
	}
	f.tickers = append(f.tickers, tk)
	return tk
}

// Advance moves the fake clock forward by d and fires eligible timers/tickers.
func (f *Fake) Advance(d time.Duration) {
	if d < 0 {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
	f.fireLocked()
}

// Set moves the fake clock to t and fires eligible timers/tickers.
func (f *Fake) Set(t time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = t
	f.fireLocked()
}

func (f *Fake) fireLocked() {
	remTimers := f.timers[:0]
	for _, tm := range f.timers {
		if !tm.done && !tm.at.After(f.now) {
			tm.done = true
			select {
			case tm.ch <- f.now:
			default:
			}
			continue
		}
		if !tm.done {
			remTimers = append(remTimers, tm)
		}
	}
	f.timers = remTimers

	remTickers := f.tickers[:0]
	for _, tk := range f.tickers {
		if tk.stopped {
			continue
		}
		for !tk.next.After(f.now) {
			select {
			case tk.ch <- tk.next:
			default:
			}
			tk.next = tk.next.Add(tk.period)
		}
		remTickers = append(remTickers, tk)
	}
	f.tickers = remTickers
}

func (t *fakeTicker) C() <-chan time.Time { return t.ch }

func (t *fakeTicker) Stop() {
	t.parent.mu.Lock()
	defer t.parent.mu.Unlock()
	t.stopped = true
}
