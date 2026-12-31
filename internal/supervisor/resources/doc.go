// Package resources enforces per-slot memory/CPU/pids limits in three tiers
// (docs/architecture/08 §4.6): R1 cgroup v2 delegation, R2 user-space watchdog
// (PSS via /proc/<pid>/smaps_rollup, pid counting in the slot PID ns, CPU
// deltas), R3 fallback. Layer L2.
//
// Red lines: never use per-slot RLIMIT_NPROC (node-wide kuid counter, spec T4);
// never use RLIMIT_AS (V8/WASM reservations cause false kills).
// Allowed deps: procs (Group type), probe (ResourceTier), pkg/sdk/supervisorv1, internal/pkg/**.
package resources
