package slot

import (
	"sync"
	"time"
)

// FourSignalIdleJudge implements the zero-false-kill idle suspension judge
// (docs/architecture/08 §4.5): all four signals must be idle twice, separated
// by confirmWindow.
type FourSignalIdleJudge struct {
	defaultSuspendAfter time.Duration
	confirmWindow       time.Duration
	cpuThreshold        time.Duration

	mu          sync.Mutex
	firstIdleAt map[string]time.Time
	customIdle  map[string]time.Duration
}

// NewIdleJudge constructs a FourSignalIdleJudge.
func NewIdleJudge(defaultSuspendAfter, confirmWindow, cpuThreshold time.Duration) *FourSignalIdleJudge {
	if defaultSuspendAfter <= 0 {
		defaultSuspendAfter = 30 * time.Minute
	}
	if confirmWindow < 0 {
		confirmWindow = 60 * time.Second
	}
	if cpuThreshold <= 0 {
		cpuThreshold = 100 * time.Millisecond
	}
	return &FourSignalIdleJudge{
		defaultSuspendAfter: defaultSuspendAfter,
		confirmWindow:       confirmWindow,
		cpuThreshold:        cpuThreshold,
		firstIdleAt:         make(map[string]time.Time),
		customIdle:          make(map[string]time.Duration),
	}
}

// SetSuspendAfter overrides the idle threshold for a specific sandbox.
func (j *FourSignalIdleJudge) SetSuspendAfter(sandboxID string, d time.Duration) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if d > 0 {
		j.customIdle[sandboxID] = d
	} else {
		delete(j.customIdle, sandboxID)
	}
}

// Forget clears tracked state when a sandbox stops or revokes.
func (j *FourSignalIdleJudge) Forget(sandboxID string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.firstIdleAt, sandboxID)
	delete(j.customIdle, sandboxID)
}

// Observe evaluates all four signals at timestamp now.
// Returns true only when all four signals are idle AND have remained idle
// through the second confirmation check (now - firstIdleAt >= confirmWindow).
func (j *FourSignalIdleJudge) Observe(sandboxID string, s IdleSignals, now time.Time) bool {
	j.mu.Lock()
	defer j.mu.Unlock()

	suspendAfter := j.defaultSuspendAfter
	if custom, ok := j.customIdle[sandboxID]; ok {
		suspendAfter = custom
	}

	if !isAllFourIdle(s, now, suspendAfter, j.cpuThreshold) {
		delete(j.firstIdleAt, sandboxID)
		return false
	}

	first, seen := j.firstIdleAt[sandboxID]
	if !seen {
		j.firstIdleAt[sandboxID] = now
		return false
	}
	if now.Sub(first) >= j.confirmWindow {
		return true
	}
	return false
}

func isAllFourIdle(s IdleSignals, now time.Time, suspendAfter, cpuThreshold time.Duration) bool {
	// Signal 1: no active turns and not already draining.
	if s.ActiveTurns > 0 || s.Draining {
		return false
	}
	// Signal 2: no active terminals (B1 fix).
	if s.ActiveTerminals > 0 {
		return false
	}
	// Signal 3: no live WS/HTTP streams and traffic quiet for >= suspendAfter.
	if s.LiveWS > 0 || s.InflightHTTP > 0 {
		return false
	}
	if !s.LastByteAt.IsZero() && now.Sub(s.LastByteAt) < suspendAfter {
		return false
	}
	// Signal 4: process tree CPU delta below threshold.
	if s.CPUDelta > cpuThreshold {
		return false
	}
	return true
}
