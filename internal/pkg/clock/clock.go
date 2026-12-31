// Package clock provides an injectable time source so state machines
// (idle judge, leases, wake TTLs, revoke deadlines) are deterministic in tests.
package clock

import "time"

// Clock abstracts wall-clock time.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
	NewTicker(d time.Duration) Ticker
}

// Ticker abstracts time.Ticker.
type Ticker interface {
	C() <-chan time.Time
	Stop()
}
