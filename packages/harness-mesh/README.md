# packages/harness-mesh — L1 Open-Source DSH Plugin Suite

`harness-mesh` is **L1** of the four-layer architecture: a modular set of open-source TypeScript ESM plugins running on top of vanilla `@deepseek-ai/dsh` (L0). Community users get encrypted peer networking, remote sessions/files/workspaces, cloud sandbox headless control, and Click-to-Wake with zero proprietary components. Enterprise overlays (L2) may only subscribe to neutral events or substitute service implementations—never modify L1 in reverse.

## Package Inventory & Dependency Graph

```mermaid
flowchart TB
  SH["harness-shared (contracts + RPC + lineage + device-identity)"]
  AC["harness-account (default MeshAccountProvider)"]
  DN["harness-devicenet (host: DeviceNet runtime + ControlPlaneAdapter)"]
  GK["harness-gatekeeper (host: v2 3-channel framing + 0600 UDS + role ACL)"]
  HC["harness-headless-control (host: /internal/control/*)"]
  RS["harness-remote-session"]
  RF["harness-remote-files"]
  RW["harness-remote-workspace-ui (client)"]
  DP["harness-devicenet-panel (client, native DOM)"]
  AC --> SH
  DN --> SH
  GK --> SH
  HC --> SH
  HC --> AC
  RS --> DN
  RF --> DN
  RW --> SH
  DP --> SH
```

| Package | Side | Responsibility | Provided Services / Events | Allowed Dependencies |
|---|---|---|---|---|
| `harness-shared` | host + client | Neutral contracts, `ConnectionRpcProtocol`, session lineage, `device-identity`, `ControlPlaneAdapter` | Types, helpers, `whenSignedIn()` | Vanilla DSH APIs, Node built-ins |
| `harness-account` | host + client | Default `MeshAccountProvider`: pairing-code flow, headless injection, static config | `ctx.meshAccount`; `mesh/account-changed` | `harness-shared` |
| `harness-devicenet` | host | DeviceNet runtime, `ControlPlaneAdapter` HTTP client, WebSocket signaling client | `ctx.meshControlPlane`, `ctx.meshDeviceNetwork` | `harness-shared` |
| `harness-gatekeeper` | host | v2 3-channel framing, `0600` UDS direct entry, `owner`/`app_locked`/`guest`/`supervisor` ACL, `harness.dsh.v2` protocol negotiation | `ctx.harnessGatekeeper` | `harness-shared` |
| `harness-headless-control` | host | `/internal/control/{auth,runtime-state,drain,sessions/:id/bootstrap}`, token auth, runtime tracker, bootstrap store | `ctx.harnessSessionContext`; `harness/credentials-injected`, `harness/session-bootstrapped` | `harness-shared`, `harness-account` |
| `harness-remote-session` | host | Cross-device remote sessions | — | `harness-devicenet`, `harness-shared` |
| `harness-remote-files` | host | Cross-device remote filesystem | — | `harness-devicenet`, `harness-shared` |
| `harness-remote-workspace-ui` | client | Remote workspace UI (DSH slots + native DOM) | Slot registrations | `harness-shared` |
| `harness-devicenet-panel` | client | Devices management panel (zero-framework native DOM + DSH CSS variables) | `sidebar.panellist` / `main` slots | `harness-shared` |

## Invariants

1. **Zero proprietary dependencies**: never import enterprise packages or reference proprietary platform names, service prefixes, or internal domains. Use `mesh/*` and `harness*` prefixes exclusively.
2. **Acyclic dependency flow**: all edges point toward `harness-shared`; client packages never import host implementations.
3. **Protocol compatibility**: prefer `harness.dsh.v2` while retaining legacy protocol ID negotiation during handshake.
4. **Wire compatibility**: control-plane wire calls follow `pkg/sdk/meshv1` (`/v1/mesh` and `/client` compat prefixes are byte-compatible).
5. **Reproducible packaging**: `scripts/pack-mesh-bundle.mjs` emits a deterministic overlay tarball with `overlay-manifest.json`, `cordis.harness-mesh.yml`, and `files.sha256`.
