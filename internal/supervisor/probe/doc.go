// Package probe performs one-shot startup capability detection and derives
// the isolation level and resource tier (docs/architecture/08 §4.7). Layer L2.
//
// Probes: unshare(CLONE_NEWUSER); bwrap --unshare-user --unshare-pid --proc /proc -- true;
// nested inner bwrap profile inside the outer profile; /sys/fs/cgroup writability;
// landlock-run --probe; pasta --version.
//
// Output: Result, exported via /v1/capacity.isolationLevel and /readyz reasons.
// Allowed deps: config, pkg/southbound/v1, internal/pkg/**.
// Forbidden: slot, proxy, api.
package probe
