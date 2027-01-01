# harness-sandbox Architecture

This repository is the execution side of the Harness open-source matrix: its main program is `harness-supervisor`, which runs isolated application instances (sandboxes) on a server on behalf of `harness-control`.

> Umbrella vision, glossary, and cross-repo iron laws: [`WORLD.md`](../harness/WORLD.md).

## What Is in This Repo

- **`harness-supervisor` (main program)** — PID-1 multi-slot executor (`cmd/harness-supervisor`, `internal/supervisor/*`).
- **`harness-inner-bwrap` (helper for inner isolation)** — Pure-Go inner `bwrap` argv rewriter (`cmd/harness-inner-bwrap`, `internal/innerbwrap`).
- **Slot runtime images** — `runtime/base/Dockerfile`, `runtime/serve/bootstrap.mjs`, `runtime/base/cordis.base.yml`, `runtime/overlay/`.
- **Deploy packages** — `deploy/docker/` (Nginx + Tailscale `derper` + `harness-control` + PostgreSQL 16 + Redis 7 + `harness-supervisor`), `deploy/helm/harness-sandbox/`, and `deploy/k8s/`.

## 1. Internal Layering and Package Boundaries

`harness-sandbox` owns **zero database tables and zero control-plane logic**. Its Go packages implement the southbound executor protocol imported from `github.com/FusionSync/harness-control/pkg/southbound/v1`.

```mermaid
flowchart TB
  SB["harness-control<br/>pkg/southbound/v1 (external contract)"]
  CMD1["cmd/harness-supervisor<br/>PID-1 Multi-Slot Executor"]
  CMD2["cmd/harness-inner-bwrap<br/>Inner Secret-Masking bwrap Wrapper"]

  subgraph Sup["internal/supervisor"]
    L3["L3: api, proxy<br/>/v1/slots*, /v1/capacity, /v1/metrics, UDS HTTP/WS Proxy"]
    L2["L2: slot<br/>Slot State Machine, fd3 Secret Pipe, 4-Signal Idle Judge"]
    L1["L1: sandbox, storage, procs, resources, probe, logredact, metrics, config"]
  end

  IB["internal/innerbwrap<br/>Pure argv rewriter"]
  L0["L0: internal/pkg/{clock,ids,lifecycle,metrics,secret}"]

  CMD1 --> L3
  CMD1 --> L2
  CMD1 --> L1
  CMD2 --> IB
  L3 --> L2
  L3 --> L1
  L2 --> L1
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
| `cmd/harness-supervisor` | PID-1 entrypoint (`PR_SET_CHILD_SUBREAPER`), probes kernel isolation baseline, runs idle reaper and HTTP/mTLS/Bearer southbound server. |
| `cmd/harness-inner-bwrap` | Thin wrapper invoked by in-slot tools to rewrite inner `bwrap` arguments (`internal/innerbwrap`), masking credentials and Gatekeeper sockets. |
| `internal/supervisor/api` | Implements `pkg/southbound/v1` HTTP routes (`/v1/slots`, `/v1/slots/{id}`, `/v1/slots/{id}/drain`, `/v1/slots/{id}/control/{action}`, `/v1/slots/{id}/proxy/*`, `/v1/capacity`, `/v1/metrics`, `/healthz`, `/readyz`). |
| `internal/supervisor/proxy` | Streaming HTTP and RFC 6455 WebSocket reverse proxy over `0600` slot Gatekeeper UDS; strips inbound `Authorization`/`Cookie`/`X-Harness-*`, injects in-memory `gatekeeperToken`, and severs WS with close code `1008` on revoke. |
| `internal/supervisor/slot` | Slot state machine (`Free -> Preparing -> Starting -> Ready/Busy -> Draining/Stopping/Revoking -> Free`), CSPRNG secret generation + `fd3` one-shot delivery, 4-signal zero-false-kill idle judge. |
| `internal/supervisor/storage` | Storage-root traversal & symlink escape prevention, `.harness-lock.json` flock + monotonic epoch fencing, and **Slot Runtime Mount Profile** mapping generic `southboundv1.MountKind` to concrete paths. |
| `internal/supervisor/sandbox` | Pure outer `bwrap` argv builder enforcing R10 security invariants (no `--disable-userns`, no `/proc` overmount, whitelisted env with zero secrets) and optional `pasta` isolated netns. |
| `internal/supervisor/procs` | Process-group spawner, `SIGCHLD` reaper, and complete tree terminator (`SIGTERM -> SIGKILL` within revoke deadline). |
| `internal/supervisor/resources` | Cgroup v2 delegation (Tier R1) and userspace memory/PID watchdog (Tier R2). |
| `internal/supervisor/probe` | Startup kernel capability probe selecting isolation level (`L0`, `L1`, `L1+`, `L2`, `L3`) and permitted modes. |

## 2. Generic Southbound Mount Kinds -> DSH Runtime Profile

`harness-control` is strictly domain-agnostic and sends only logical `southboundv1.MountKind` values. `harness-supervisor` maps those kinds using its slot runtime profile (`storage.DSHMountProfile()`):

| Logical `southboundv1.MountKind` | DSH Runtime Profile Target | Notes |
|---|---|---|
| `app-home` | `/home/sandbox/.dsh` | Per-instance persistent application state & mesh identity |
| `workspace` | `/home/sandbox/workspace` | Per-instance persistent working directory |
| `cache` | `/home/sandbox/.cache` | Optional persistent cache volume |
| `shared` | `mount.Target` (default `/home/sandbox/clouddrive`) | Rejects `/proc/*` and `/run/harness/*` |

## 3. Isolation Layers and Security Invariants

1. **Non-root UID/GID 1000:1000**: `harness-supervisor` and all slot workloads run as non-root `1000:1000` with `read_only: true` root filesystems and zero setuid/setgid binaries.
2. **Outer + Inner `bubblewrap` Isolation**:
   - Outer `bwrap` isolates user/PID/IPC/UTS/(optional `pasta` netns) namespaces, masks host storage and sibling run dirs, mounts only the slot's own `app-home`, `workspace`, and private `0700` `/run/harness/slot` socket dir.
   - Inner `harness-inner-bwrap` masks sensitive paths so untrusted commands spawned inside a slot cannot read Gatekeeper sockets or host tokens.
3. **Memory-only `fd3` Secrets**: Per-slot `gatekeeperToken`, `supervisorToken`, and `internalToken` are written once to an anonymous pipe on file descriptor 3; `runtime/serve/bootstrap.mjs` reads, freezes onto `Symbol.for('harness.secrets')`, and immediately closes fd 3 before user code starts. Secrets never appear in `argv`, `env`, files, or logs (`logredact`).
4. **Dual-Lock Split-Brain Fencing**: Every `Ensure` verifies `lease.epoch` against `.harness-lock.json` on shared storage (`flock` + monotonic epoch check), rejecting stale epochs with `409 stale_epoch`.
5. **Fast Revocation (<2s)**: `DELETE /v1/slots/{id}?force=true` closes every live proxy HTTP stream and WebSocket connection (RFC 6455 close code `1008`), kills the slot process group, and releases the lock file.

## 4. Key Flows

### 4.1 Southbound Slot Ensure, `fd3` Secret Delivery, and Readiness

```mermaid
sequenceDiagram
  autonumber
  participant HC as harness-control (compute module)
  participant API as supervisor/api (/v1/slots)
  participant Slot as slot.Manager
  participant Sto as storage (Profile + Locker)
  participant Bwrap as Outer bwrap + bootstrap.mjs
  participant App as In-Slot App (@harness-mesh/*)

  HC->>API: POST /v1/slots { instanceId, mounts: [app-home, workspace], lease.epoch }
  API->>Slot: Ensure(req)
  Slot->>Sto: Resolve mounts via DSHMountProfile (app-home -> /home/sandbox/.dsh)
  Slot->>Sto: Acquire .harness-lock.json (reject 409 stale_epoch if epoch < disk)
  Slot->>Slot: Generate 3 CSPRNG secrets & open fd3 pipe
  Slot->>Bwrap: Spawn outer bwrap (UID 1000, --ro-bind / /, private 0700 slot dir)
  Slot->>Bwrap: Write Fd3Payload JSON once to fd 3 & close pipe
  Bwrap->>App: bootstrap.mjs freezes secrets on Symbol & closes fd 3
  App->>App: Start Gatekeeper on 0600 /run/harness/slot/gatekeeper.sock
  Slot->>App: Poll GET /internal/control/runtime-state over UDS (200 OK)
  API-->>HC: 200 EnsureResponse { slot, state: "Ready", proxyBase: "/v1/slots/<id>/proxy" }
```

### 4.2 Data-Plane HTTP/WS Proxy and Fast Revocation (`<2s`)

```mermaid
sequenceDiagram
  autonumber
  participant HC as harness-control (compute proxy)
  participant Sup as supervisor/api + proxy
  participant GK as Slot Gatekeeper (0600 UDS)
  participant Slot as slot.Manager

  HC->>Sup: HTTP / WS /v1/slots/{id}/proxy/* (Bearer supervisor-api-key)
  Sup->>Sup: Strip Authorization, Cookie, X-Harness-*; inject slot gatekeeperToken
  Sup->>GK: Forward stream / WS over Unix domain socket
  GK-->>Sup: Response / WS frames
  Sup-->>HC: Streamed response / WS frames

  Note over HC,Slot: Instance deleted or revoked
  HC->>Sup: DELETE /v1/slots/{id}?force=true
  Sup->>Slot: Revoke(id)
  Slot->>Sup: proxy.CloseAll(id) -> send WS close 1008 & sever TCP/UDS
  Slot->>Slot: Kill process group & release .harness-lock.json
  Sup-->>HC: 200 { status: "revoked" }
```

## 5. Relationships

- **Depends on**:
  - [`harness-control`](../harness-control): imports `github.com/FusionSync/harness-control/pkg/southbound/v1` (contract types, routes, and error codes). During split development, `go.mod` uses a temporary local `replace` pointing to `../harness-control` until a tagged release is published.
  - [`harness-mesh`](../harness-mesh): slot runtime overlays package `@harness-mesh/*` (including optional `@harness-mesh/headless-control`) built/packed directly from `../harness-mesh` via `scripts/pack-mesh-overlay.mjs` (never copied into this repository).
- **Depended on by**: Nothing in the Harness repository matrix.
