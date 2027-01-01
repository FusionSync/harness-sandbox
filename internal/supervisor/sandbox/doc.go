// Package sandbox builds the OUTER per-slot bwrap argv and attaches optional
// per-slot netns via pasta. Layer L2.
//
// ArgvBuilder is a pure function, golden-tested (testdata/*.golden). It MUST
// reject: --disable-userns, --ro-bind /proc, and any mount whose target is
// under /proc/ (these break nested bwrap or leak PIDs).
//
// Input: OuterSpec (from slot + profile + storage + config). Output: []string argv, env whitelist.
// Allowed deps: config, storage (MountPlan type), pkg/southbound/v1, internal/pkg/**.
// Forbidden: slot, procs (spawning is procs' job), proxy, api.
package sandbox
