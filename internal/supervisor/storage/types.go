package storage

import (
	"context"
	"errors"
	"time"

	southboundv1 "github.com/FusionSync/fusion-control/pkg/southbound/v1"
)

// LockFileName is created at the root of each sandbox storage directory.
const LockFileName = ".fusion-lock.json"

// Errors.
var (
	ErrOutsideRoot = errors.New("storage: mount source resolves outside the storage root")
	ErrStaleEpoch  = errors.New("storage: lease epoch is older than the lock file epoch")
	ErrLockHeld    = errors.New("storage: lock held by another holder with a live lease")
)

// MountPlan is a resolved, validated bind mount.
type MountPlan struct {
	Kind     southboundv1.MountKind
	HostPath string // absolute, under storage root
	Target   string // absolute path inside the sandbox
	ReadOnly bool
}

// Resolver turns wire mounts into MountPlans.
type Resolver interface {
	Resolve(sandboxID string, m southboundv1.Mount) (MountPlan, error)
	// Prepare ensures directories exist with 1000:1000 0700 (no recursive chown).
	Prepare(ctx context.Context, plans []MountPlan) error
}

// ProfiledResolver extends Resolver to resolve mounts against a per-slot MountProfile.
type ProfiledResolver interface {
	Resolver
	ResolveWithProfile(sandboxID string, m southboundv1.Mount, profile MountProfile) (MountPlan, error)
}

// LockFile is the JSON content of LockFileName.
type LockFile struct {
	SandboxID  string    `json:"instanceId"`
	Holder     string    `json:"holder"` // pod name
	Epoch      int64     `json:"epoch"`
	Generation int64     `json:"generation"`
	AcquiredAt time.Time `json:"acquiredAt"`
}

// DirLocker implements the storage half of the dual lock.
// Acquire MUST fail with ErrStaleEpoch if lf.Epoch < existing.Epoch.
type DirLocker interface {
	Acquire(ctx context.Context, dir string, lf LockFile) error
	Release(ctx context.Context, dir string, lf LockFile) error
	Read(ctx context.Context, dir string) (LockFile, bool, error)
}
