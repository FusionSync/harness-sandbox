// Package sandbox builds the OUTER per-slot bwrap argv and attaches optional
// per-slot netns via pasta (docs/architecture/08 §1.3, §2.2 N1). Layer L2.
//
// ArgvBuilder is a pure function, golden-tested (testdata/*.golden). It MUST
// reject: --disable-userns, --ro-bind /proc, and any mount whose target is
// under /proc/ (these break nested DSH bwrap or leak PIDs; see spec T1, #6-#10).
//
// Input: OuterSpec (from slot + storage + config). Output: []string argv, env whitelist.
// Allowed deps: config, storage (MountPlan type), pkg/sdk/supervisorv1, internal/pkg/**.
// Forbidden: slot, procs (spawning is procs' job), proxy, api.
package sandbox
