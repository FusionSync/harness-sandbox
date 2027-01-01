# fusion-supervisor Architecture

This repository is the **generic execution side** of the Fusion open-source matrix: its main program is `fusion-supervisor`, which runs isolated application instances (sandboxes) on a server on behalf of `fusion-control`. Its core contains **zero application-specific code**; versioned **Runtime Profiles** (`profiles/v1`) describe what runs inside each slot.

> Umbrella vision, glossary, and cross-repo iron laws: [`WORLD.md`](https://github.com/FusionSync/fusion/blob/main/WORLD.md).

## What Is in This Repo

- **`fusion-supervisor` (main program)** — PID-1 multi-slot executor (`cmd/fusion-supervisor`, `internal/supervisor/*`).
- **`profiles/v1`** — Versioned runtime profile Go types, embedded JSON Schema (`profiles/v1/profile.schema.json`), YAML/JSON loader, validator, and profile registry.
- **`fusion-inner-bwrap` (helper for inner isolation)** — Pure-Go inner `bwrap` argv rewriter (`cmd/fusion-inner-bwrap`, `internal/innerbwrap`).
- **Generic base runtime image & example profile** — `runtime/base/Dockerfile`, `runtime/serve/bootstrap.mjs`, and `examples/profiles/static-web/`.
- **Deploy packages** — `deploy/docker/` (Nginx + Tailscale `derper` + `fusion-control` + PostgreSQL 16 + Redis 7 + `fusion-supervisor`), `deploy/helm/fusion-supervisor/`, and `deploy/k8s/`.

## 1. Internal Layering and Package Boundaries

`fusion-supervisor` owns **zero database tables, zero control-plane logic, and zero application-specific logic**. Its Go packages implement the southbound executor protocol imported from `github.com/FusionSync/fusion-control/pkg/southbound/v1`.

```mermaid
flowchart TB
  SB["fusion-control<br/>pkg/southbound/v1 (external contract)"]
  PR["profiles/v1<br/>Versioned Runtime Profile Schema, Loader & Registry"]
  CMD1["cmd/fusion-supervisor<br/>PID-1 Multi-Slot Executor"]
  CMD2["cmd/fusion-inner-bwrap<br/>Inner Secret-Masking bwrap Wrapper"]

  subgraph Sup["internal/supervisor"]
    L3["L3: api, proxy<br/>/v1/slots*, /v1/capacity, /v1/metrics, UDS/TCP HTTP/WS Proxy"]
    L2["L2: slot<br/>Profile-Driven Slot State Machine, fd3/File Secrets, Health Checks, Idle Judge"]
    L1["L1: sandbox, storage, procs, resources, probe, logredact, metrics, config"]
  end

  IB["internal/innerbwrap<br/>Pure argv rewriter"]
  L0["L0: internal/pkg/{clock,ids,lifecycle,metrics,secret}"]

  CMD1 --> PR
  CMD1 --> L3
  CMD1 --> L2
  CMD1 --> L1
  CMD2 --> IB
  L3 --> L2
  L3 --> L1
  L3 --> PR
  L2 --> L1
  L2 --> PR
  L3 --> SB
  L2 --> SB
  L1 --> SB
  L1 --> L0
  L2 --> L0
  L3 --> L0
```

### Package Responsibilities

| Package | Responsibility |
|---|---|
| `profiles/v1` | Versioned `fusion.supervisor/v1` `RuntimeProfile` Go structs, embedded JSON Schema (`profile.schema.json`), YAML/JSON loader, validator, template renderer, and thread-safe `Registry`. |
| `cmd/fusion-supervisor` | PID-1 entrypoint (`PR_SET_CHILD_SUBREAPER`), loads profiles from `FUSION_PROFILES_DIR`, probes kernel isolation baseline, runs idle reaper and HTTP/mTLS/Bearer southbound server. |
| `cmd/fusion-inner-bwrap` | Thin wrapper invoked by in-slot tools to rewrite inner `bwrap` arguments (`internal/innerbwrap`), masking `/run/fusion` plus any profile-configured sensitive paths from `FUSION_INNER_BWRAP_MASKS`. |
| `internal/supervisor/api` | Implements `pkg/southbound/v1` HTTP routes (`/v1/slots`, `/v1/slots/{id}`, `/v1/slots/{id}/drain`, `/v1/slots/{id}/control/{action}`, `/v1/slots/{id}/proxy/*`, `/v1/capacity`, `/v1/metrics`, `/healthz`, `/readyz`). |
| `internal/supervisor/proxy` | Streaming HTTP and RFC 6455 WebSocket reverse proxy over the slot's configured Unix domain socket or loopback TCP ingress; strips inbound `Authorization`/`Cookie`/`X-Fusion-*`, optionally injects bearer auth and `X-Fusion-Role` per profile, and severs WS with close code `1008` on revoke. |
| `internal/supervisor/slot` | Profile-driven slot state machine (`Free -> Preparing -> Starting -> Ready/Busy -> Draining/Stopping/Revoking -> Free`), CSPRNG secret generation + `fd3`/tmpfs-file delivery, HTTP/socket/exec readiness checks, per-slot profile log redaction, and 4-signal zero-false-kill idle judge. |
| `internal/supervisor/storage` | Storage-root traversal & symlink escape prevention, `.fusion-lock.json` flock + monotonic epoch fencing, and per-slot `MountProfile` mapping generic `southboundv1.MountKind` to concrete profile paths. |
| `internal/supervisor/sandbox` | Pure outer `bwrap` argv builder enforcing R10 security invariants (no `--disable-userns`, no `/proc` overmount, whitelisted env with zero secrets) and optional `pasta` isolated netns. |
| `internal/supervisor/procs` | Process-group spawner, `SIGCHLD` reaper, and complete tree terminator (`SIGTERM -> SIGKILL` within revoke deadline). |
| `internal/supervisor/resources` | Cgroup v2 delegation (Tier R1) and userspace memory/PID watchdog (Tier R2). |
| `internal/supervisor/probe` | Startup kernel capability probe selecting isolation level (`L0`, `L1`, `L1+`, `L2`, `L3`) and permitted modes. |

## 2. Profile-Driven Execution (`profiles/v1`)

`fusion-control` is strictly domain-agnostic: it sends an opaque `profile` name plus logical `southboundv1.MountKind` values (`app-home`, `workspace`, `cache`, `shared`). `fusion-supervisor` looks up the named `RuntimeProfile` from its registry (loaded from `FUSION_PROFILES_DIR`) and drives every stage of slot execution from it:

| Profile Section | What It Controls |
|---|---|
| `command`, `args`, `optionalArgs`, `workingDir` | Exact executable, arguments (including conditional `ifExists` flags), and `--chdir` directory. |
| `mounts`, `tmpfs` | Maps logical `app-home`, `workspace`, `cache`, `shared` mounts to concrete in-slot paths (defaulting to `/home/sandbox/.app`, `/home/sandbox/workspace`, `/home/sandbox/.cache`, `/home/sandbox/shared`). |
| `env`, `envSecrets` | Non-secret environment variables plus env vars pointing to `0600` tmpfs secret file paths (never plaintext secrets in env). |
| `ingress` | Unix domain socket under `/run/fusion/slot/` or loopback TCP port (`0` auto-allocates a free port per slot), plus `none` or `bearer` proxy auth and optional `X-Fusion-Role` injection. |
| `control` | Optional in-slot HTTP control endpoints (`runtimeStatePath`, `drainPath`, `actionPathPrefix`) for graceful turn draining and auth/bootstrap forwarding. |
| `healthCheck` | Readiness probe: `http` (custom path/status/auth), `socket` (TCP/UDS dial), or `exec` (command exit 0), with per-profile timeout. |
| `secrets` | One-shot anonymous pipe `fd3` JSON payload with profile-selected field names and/or `0600` tmpfs files under `/run/fusion/slot/`. |
| `maskedPaths` | Sensitive files or directories relative to mount kinds, forwarded to `fusion-inner-bwrap` via `FUSION_INNER_BWRAP_MASKS`. |
| `logRedaction` | Extra RE2 regex rules merged with baseline generic redaction rules (`token=`, `Bearer`, `Cookie:`). |
| `resources`, `idleSuspendSeconds` | Per-profile default CPU/memory/PID/tmp/heap limits and idle suspension timeout. |

## 3. Isolation Layers and Security Invariants

1. **Non-root UID/GID 1000:1000**: `fusion-supervisor` and all slot workloads run as non-root `1000:1000` with `read_only: true` root filesystems and zero setuid/setgid binaries.
2. **Outer + Inner `bubblewrap` Isolation**:
   - Outer `bwrap` isolates user/PID/IPC/UTS/(optional `pasta` netns) namespaces, masks host storage and sibling run dirs, mounts only the slot's own volumes and private `0700` `/run/fusion/slot` directory.
   - Inner `fusion-inner-bwrap` masks `/run/fusion` plus every path declared in the profile's `maskedPaths` so untrusted nested commands cannot read slot credentials or supervisor sockets.
3. **Zero Plaintext Secrets in `argv`, `env`, or Persistent Storage**: Ephemeral slot tokens are delivered only through anonymous pipe `fd 3` or `0600` tmpfs files inside `/run/fusion/slot/` (unlinked on slot exit). Baseline + profile `logredact` rules scrub slot stdout/stderr.
4. **Dual-Lock Split-Brain Fencing**: Every `Ensure` verifies `lease.epoch` against `.fusion-lock.json` on shared storage (`flock` + monotonic epoch check), rejecting stale epochs with `409 stale_epoch`.
5. **Fast Revocation (<2s)**: `DELETE /v1/slots/{id}?force=true` closes every live proxy HTTP stream and WebSocket connection (RFC 6455 close code `1008`), kills the slot process group, removes tmpfs run artifacts, and releases the lock file.

## 4. Key Flows

### 4.1 Profile-Driven Slot Ensure, Secret Delivery, and Readiness

```mermaid
sequenceDiagram
  autonumber
  participant HC as fusion-control (compute module)
  participant API as supervisor/api (/v1/slots)
  participant Slot as slot.Manager
  participant Reg as profiles/v1.Registry
  participant Sto as storage (Resolver + Locker)
  participant Bwrap as Outer bwrap + Workload

  HC->>API: POST /v1/slots { instanceId, profile: "<name>", mounts: [app-home, workspace], lease.epoch }
  API->>Slot: Ensure(req)
  Slot->>Reg: Resolve(req.Profile, defaultProfile)
  Reg-->>Slot: RuntimeProfile (command, mounts, ingress, healthCheck, secrets, masks, logRedaction)
  Slot->>Sto: ResolveWithProfile(mounts, profile.Mounts)
  Slot->>Sto: Acquire .fusion-lock.json (reject 409 stale_epoch if epoch < disk)
  Slot->>Slot: Generate CSPRNG secrets; prepare fd3 pipe and/or 0600 tmpfs secret files
  Slot->>Bwrap: Spawn outer bwrap (UID 1000, profile command/env, FUSION_INNER_BWRAP_MASKS)
  opt profile.Secrets.Fd3.Enabled
    Slot->>Bwrap: Write profile fd3 JSON once & close pipe
  end
  Slot->>Bwrap: Run profile healthCheck (http | socket | exec) until ready
  API-->>HC: 200 EnsureResponse { slot, state: "Ready", proxyBase: "/v1/slots/<id>/proxy" }
```

### 4.2 Data-Plane HTTP/WS Proxy and Fast Revocation (`<2s`)

```mermaid
sequenceDiagram
  autonumber
  participant HC as fusion-control (compute proxy)
  participant Sup as supervisor/api + proxy
  participant App as Slot Ingress (Unix Socket or Loopback TCP)
  participant Slot as slot.Manager

  HC->>Sup: HTTP / WS /v1/slots/{id}/proxy/* (Bearer supervisor-api-key)
  Sup->>Sup: Strip Authorization, Cookie, X-Fusion-*; inject profile auth if configured
  Sup->>App: Forward stream / WS over configured UDS or TCP port
  App-->>Sup: Response / WS frames
  Sup-->>HC: Streamed response / WS frames

  Note over HC,Slot: Instance deleted or revoked
  HC->>Sup: DELETE /v1/slots/{id}?force=true
  Sup->>Slot: Revoke(id)
  Slot->>Sup: proxy.CloseAll(id) -> send WS close 1008 & sever connections
  Slot->>Slot: Kill process group, delete tmpfs artifacts & release .fusion-lock.json
  Sup-->>HC: 200 { status: "revoked" }
```

## 5. Relationships

- **Depends on**:
  - [`fusion-control`](https://github.com/FusionSync/fusion-control): imports `github.com/FusionSync/fusion-control/pkg/southbound/v1` (`v0.1.0+`; contract types, routes, and error codes). For local multi-repo development against an unreleased `fusion-control` checkout, use an untracked local `go.work` file (`go work init ./fusion-control ./fusion-supervisor`).
- **Depended on by**:
  - Application profile repositories such as [`dsh-harness-mesh`](https://github.com/FusionSync/dsh-harness-mesh), which provide `fusion.supervisor/v1` profiles (`profiles/dsh.yaml`) and derived container images (`FROM fusion-supervisor/runtime`).
