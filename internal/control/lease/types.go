package lease

import (
	"context"
	"errors"
	"time"
)

// Errors.
var (
	ErrHeld       = errors.New("lease: held by another holder")
	ErrNotHolder  = errors.New("lease: caller is not the current holder")
	ErrStaleEpoch = errors.New("lease: stale epoch")
)

// Epoch increases by one on every change of holder; never reused.
type Epoch int64

// Lease is a single-writer lease.
type Lease struct {
	Key       string
	Holder    string
	Epoch     Epoch
	ExpiresAt time.Time
}

// Store manages leases. Acquire on an expired lease by a new holder MUST bump Epoch.
type Store interface {
	Acquire(ctx context.Context, key, holder string, ttl time.Duration) (Lease, error)
	Renew(ctx context.Context, l Lease, ttl time.Duration) (Lease, error)
	Release(ctx context.Context, l Lease) error
	Get(ctx context.Context, key string) (Lease, bool, error)
}

// Unlock releases a named lock.
type Unlock func(ctx context.Context) error

// Locker provides short-lived named mutexes.
type Locker interface {
	Lock(ctx context.Context, name string, ttl time.Duration) (Unlock, error)
}
