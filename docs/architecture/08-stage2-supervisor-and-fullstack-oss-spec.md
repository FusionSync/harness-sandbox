# 08 — Stage 2 Supervisor Isolation & Full-Stack Open-Source Middleware Spec

> Note: Control-plane persistence, library stack, and API surface have been superseded by the v2 clean 6-table specification in [10-v2-clean-6table-and-extensible-policy-spec.md](10-v2-clean-6table-and-extensible-policy-spec.md). All kernel isolation findings, outer/inner `bubblewrap` profiles, `fd3` secret handoff, `0600` UDS Gatekeeper topology, and `.harness-lock.json` fencing rules below remain authoritative for `harness-supervisor`.

---

## 1. Ten Kernel & Runtime Empirical Truths

| # | Empirical Finding | Architectural Consequence |
|---|---|---|
| T1 | Nested `bubblewrap` works up to 3+ layers as long as the outer sandbox mounts a fresh `--proc /proc` with **zero overmounts under `/proc/*`**. Any overmount under `/proc` triggers `EPERM` (`mount_too_revealing`) in the inner sandbox. | Outer `ArgvBuilder` strictly forbids `--ro-bind /proc` and any target path under `/proc/`. |
| T2 | Default Docker/K8s (`RuntimeDefault` seccomp + default AppArmor + masked `/proc`) blocks unprivileged `bwrap` at layer 1 (`unshare` -> `mount` -> `mount proc`). | Run either **L0** (`hostUsers: false` + `procMount: Unmasked` + custom seccomp/AppArmor on K8s >= 1.33) or **L1** (`privileged: true` + non-root `UID 1000:1000` + `readOnlyRootFilesystem: true` + zero setuid binaries). |
| T3 | `bubblewrap >= 0.11` removed setuid mode entirely. | Unprivileged UserNS is the only supported `bwrap` mode. |
| T4 | `RLIMIT_NPROC` is accounted globally per real UID across the host—one slot exhausting `RLIMIT_NPROC` breaks sibling slots. | **Never set per-slot `RLIMIT_NPROC`**; enforce process limits via Cgroup v2 `pids.max` or userspace PID watchdog. |
| T5 | Sibling slots sharing a network namespace can reach abstract UDS (`\0name`) and loopback TCP servers started by an agent. | High-sensitivity autonomous agent slots support per-slot isolated netns via `pasta` (`--unshare-net`). |
| T6 | Vanilla DSH's inner sandbox uses `--ro-bind / /`, which would allow agent shell commands to read `$DSH_HOME/.credentials.yaml` (HMAC key for local DSH cookies) and forge owner cookies. | Inject `harness-inner-bwrap` via DSH's official `runnerCommand` setting to mask `.credentials.yaml`, `/run/harness`, and sensitive storage dirs before execing `bwrap`. |
| T7 | DSH WebServer binds loopback IP only, whereas `harness-gatekeeper` supports a `0600` Unix domain socket (`direct-uds`) and a dedicated `supervisor` role restricted strictly to local UDS for `/internal/control/*`. | Zero patches to upstream DSH WebServer; Gatekeeper UDS is the sole ingress per slot. |
| T8 | Client UI plugin bundles add ~22 MiB RSS even when unevaluated; headless DSH host RSS is ~260–350 MiB per slot. | Strip client UI plugins in headless cloud images; size fixed container memory budgets accordingly. |
| T9 | `harness-mesh` / DeviceNet transport uses pure JS with zero custom native `.node` builds; native addons come solely from vanilla `@deepseek-ai/dsh`. | Overlay bundles stay platform-independent and deterministic. |
| T10 | Authoritative DSH session state uses append-only `.jsonl.zstd` and atomic-rename JSON files; SQLite is strictly `:memory:` for derived FTS indexes. | Enforce zero SQLite files on shared network storage. |

---

## 2. Outer & Inner `bubblewrap` Profiles

### 2.1 Outer Slot Profile (`internal/supervisor/sandbox`)

```text
bwrap
  --unshare-user --uid 1000 --gid 1000
  --unshare-pid --unshare-ipc --unshare-uts --unshare-cgroup-try
  [--unshare-net]                               # network=isolated (pasta)
  --die-with-parent --new-session
  --ro-bind / /
  --dev /dev --proc /proc                       # fresh proc; zero /proc/* overmounts
  --tmpfs /tmp --size <tmpBytes> --perms 1777
  --tmpfs /run
  --bind  <hostSlotRun>    /run/harness/slot    # 0700 private UDS directory
  --bind  <root>/dsh-home  /home/sandbox/.dsh
  --bind  <root>/workspace /home/sandbox/workspace
  [--bind <root>/shared    /home/sandbox/clouddrive]
  --tmpfs /home/sandbox/.cache --tmpfs /home/sandbox/.npm
  --setenv HOME /home/sandbox --setenv DSH_HOME /home/sandbox/.dsh
  --chdir /home/sandbox/workspace
  -- /opt/harness/node/bin/node --max-old-space-size=<heapMiB> --import /opt/harness/serve/bootstrap.mjs \
     /opt/harness/dsh/lib/bin.js web --patch /opt/harness/base/cordis.base.yml \
     [--patch /opt/harness/overlay/cordis.overlay.yml] --host 127.0.0.1 --port 0 --no-open
```

Forbidden flags (rejected by `ArgvBuilder` with error): `--disable-userns`, `--ro-bind /proc`, and any bind/tmpfs destination under `/proc/`.

### 2.2 Inner Masking Wrapper (`cmd/harness-inner-bwrap`)

Configured via `sandbox.runnerCommand: ['/opt/harness/bin/harness-inner-bwrap']`. Before the final `--`, it injects:

```text
--ro-bind /opt/harness/empty  $DSH_HOME/.credentials.yaml
--tmpfs   /run/harness
```

This closes T6 (credential leakage to agent Bash) and guarantees fail-closed `bwrap` execution without silent fallback to Landlock.

---

## 3. `fd3` Memory-Only Secret Handoff & Slot State Machine

1. `harness-supervisor` creates a pipe, passes the read end as file descriptor `3` (`ExtraFiles`), writes JSON `{"v":1,"gatekeeperToken":"...","supervisorToken":"...","internalToken":"...","socket":"/run/harness/slot/gatekeeper.sock"}`, and closes the write end.
2. `runtime/serve/bootstrap.mjs` reads fd `3` synchronously before DSH initializes, freezes the parsed object at `globalThis[Symbol.for('harness.secrets')]`, and closes fd `3`. Zero tokens ever touch environment variables, CLI argv, logs, or disk.
3. **Slot States**: `Free -> Preparing -> Starting -> Ready <-> Busy -> Draining -> Stopping/Revoking -> Free`.
4. **Dual-Lock Split-Brain Fencing**: `Ensure` validates the monotonic `lease.epoch` against `.harness-lock.json` on disk; stale epochs fail immediately with `stale_epoch` (`409`).
5. **Forced Revocation (`<2s`)**: closes all active UDS/HTTP/WS proxy streams (sending RFC 6455 close code `1008`), kills the slot process group, releases `.harness-lock.json`, and returns capacity to `Free`.
