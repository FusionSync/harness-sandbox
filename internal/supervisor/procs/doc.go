// Package procs owns process trees: spawning with Setpgid + Pdeathsig and
// ExtraFiles (fd3), PID-1 child subreaping (PR_SET_CHILD_SUBREAPER + wait4 loop),
// graceful terminate and hard kill (kill(-pgid) / cgroup.kill). Layer L2.
//
// Guarantee: no orphan survives a slot stop or a supervisor crash
// (outer bwrap --die-with-parent + --unshare-pid).
// Allowed deps: internal/pkg/**. Forbidden: slot, sandbox, proxy, api.
package procs
