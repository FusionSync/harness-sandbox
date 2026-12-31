// Package persist is the home of storage adapters implementing the Repository
// ports declared by domain packages (mesh.Repository, mesh.PresenceStore,
// grant.Repository, scheduler.IntentRepository, wake.PendingStore,
// lease.Store, lease.Locker).
//
// Planned sub-packages (created by the development models):
//
//	persist/memory    Stage 3A — in-memory, single replica, tests and local dev
//	persist/postgres  Stage 3B — MeshNode / Grant / Intent tables (driver dependency
//	                  requires an architecture review entry in go.mod)
//	persist/redis     Stage 3B — presence TTL, leases + epochs, locks, pending wake signals
//
// Red lines: adapters may import domain packages; domain packages MUST NOT import
// persist/**; only cmd/harness-control wires adapters. No SQLite.
package persist
