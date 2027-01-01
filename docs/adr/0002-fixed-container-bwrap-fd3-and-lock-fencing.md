# ADR-0002: Multi-Slot `bubblewrap` Isolation, `fd3` Secrets, and `.harness-lock.json` Fencing

- **Status**: Accepted
- **Date**: 2027-01-01

## Context

Running multiple isolated user application instances per fixed host container minimizes cold-start latency (<1.5s Click-to-Wake) and container overhead, but requires strict multi-tenant isolation, memory-only secret delivery, and split-brain prevention across hosts sharing RWX storage.

## Decision

1. **Outer + inner `bubblewrap`**: `harness-supervisor` spawns each slot under outer `bwrap` (non-root UID 1000, unshared user/PID/IPC/UTS and optional `pasta` netns, masked sibling storage/run dirs, zero `/proc` overmounts) and ships `harness-inner-bwrap` to mask credentials and Gatekeeper UDS paths for nested commands.
2. **One-shot `fd3` secret pipe**: Slot tokens (`gatekeeperToken`, `supervisorToken`, `internalToken`) are written once to fd 3; `runtime/serve/bootstrap.mjs` freezes them on `Symbol.for('harness.secrets')` and immediately closes fd 3.
3. **Dual-lock fencing**: Every `Ensure` enforces `flock` + monotonic `lease.epoch` against `.harness-lock.json` on shared storage, rejecting stale epochs with `409 stale_epoch`.

## Consequences

- **Positive**: Sub-second slot startup and <2s revocation (severing WS with code `1008`) with zero secrets on disk or in `/proc/*/environ`.
- **Trade-off**: Requires user-namespace support (`L0` with `hostUsers: false` on K8s >= 1.33, or `L1` non-root privileged container on older kernels).
