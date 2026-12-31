# 03 — Single-Container Multi-Instance Isolation & Go PID-1 Supervisor

> Note: Per-slot `RLIMIT_NPROC` was later superseded by [08-stage2-supervisor-and-fullstack-oss-spec.md](08-stage2-supervisor-and-fullstack-oss-spec.md) because `RLIMIT_NPROC` is per-UID rather than per-slot.

## 1. In-Container Process Topology

The container's native **PID 1** is static Go **`harness-supervisor`** (~15 MiB resident memory):
- Reaps zombie child processes natively (`PR_SET_CHILD_SUBREAPER`, `SIGCHLD` + `wait4`) and handles graceful `SIGTERM` draining.
- Runs each user slot inside its own process group (`PGID`) and `bubblewrap` tree (`--die-with-parent`) so idle suspend or forced revocation reclaims the entire process tree atomically.

## 2. Six-Layer Isolation Defense

1. **Filesystem, PID/IPC & UserNS Isolation (`bubblewrap`)**:
   - `--ro-bind / /` and read-only `/opt/harness` runtime assets.
   - `--unshare-user --uid 1000 --gid 1000 --unshare-pid --unshare-ipc` isolating cross-slot signals, `ptrace`, and `/proc` process visibility.
   - Dedicated per-slot `--tmpfs /tmp` and exact `--bind` mounts for the slot's own storage directories only.
2. **Adaptive Capability Probing (No Silent Unisolated Fallback)**:
   - Probes kernel capabilities at startup and reports `isolationLevel` (`L0`, `L1`, `L1+`, `L2`, `L3`).
   - Refuses to start unisolated unless `ALLOW_LANDLOCK_FALLBACK=true` is explicitly opted in for legacy dev kernels.
3. **Private `0600` Unix Domain Sockets (Eliminating Loopback Port Scanning)**:
   - `harness-supervisor` communicates with each slot's `harness-gatekeeper` exclusively over a private `0600` UDS (`/run/harness/slots/<n>/gatekeeper.sock`) invisible to sibling slots.
4. **Noisy-Neighbor Resource Controls (Cgroup v2 / Rlimit / Node Heap Cap)**:
   - Enforces per-slot `RLIMIT_NOFILE`, Node `--max-old-space-size`, and Cgroup v2 `memory.max`/`cpu.max`/`pids.max` where delegated.
5. **Memory-Only Secret Handoff (`fd3`, Zero Env/Disk Exposure)**:
   - Constructs a strict `cmd.Env` allowlist with zero control-plane or supervisor tokens.
   - Delivers ephemeral slot tokens over pipe `fd 3` read and closed immediately by `bootstrap.mjs`.
6. **Privilege Escalation Prevention**:
   - Strips all setuid/setgid binaries from the container image, runs strictly as UID `1000:1000`, and locks sandbox presets to `workspace-write`.
