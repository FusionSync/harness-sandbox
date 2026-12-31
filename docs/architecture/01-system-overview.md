# 01 — Unified Node Model, Launch Topologies & Three-Layer Open-Source Decoupling

> Historical baseline design. For the authoritative v2 control-plane schema and API surface, see [10-v2-clean-6table-and-extensible-policy-spec.md](10-v2-clean-6table-and-extensible-policy-spec.md).

## 1. Unified Compute Node Model (Mode C)

The system separates thin UI clients (desktop, web, mobile) from homogeneous headless compute nodes (`harness-serve`) across four peer topologies:

1. **Local Serve**: embedded daemon launched by the desktop shell, available offline.
2. **Peer Serve**: user-owned macOS / Windows / Linux workstations with remote access enabled.
3. **Standalone BYO Serve**: user-managed GPU or Linux dev boxes paired via one-time pairing codes.
4. **Cloud Sandbox Serve**: isolated DSH slots orchestrated by `harness-sandbox`.

**Relationship between Personal Cloud Hosts and Autonomous Agent Pools**:
- **Same runtime image, logically separated pools**: both pools run the identical `harness-serve` headless core and `host` plugin set, isolated into a personal cloud host pool (free mode) and a managed autonomous-agent pool (policy-locked mode) so personal experimentation never impacts managed agent availability.
- **Shared cloud drive**: both pools can mount the same user's `/home/sandbox/clouddrive` directory via declarative `mounts`.
- **Selectable execution target**: because all four node classes share the same runtime protocol, advanced users can route autonomous agent runs to their personal cloud host or paired workstation over its persistent tunnel.

## 2. Single `harness-serve` Core, Three Launch Shells

- **Shared `harness-serve` core**: pure Node (`>=22.18`) host daemon (`harness-gatekeeper` + headless DSH + `host` plugins, zero Electron or browser UI code).
- **Topology 1 — Desktop GUI Launch**: Electron shell spawns local `harness-serve` via `ELECTRON_RUN_AS_NODE=1` and loads `ui` plugins in the renderer.
- **Topology 2 — Standalone CLI Launch**: `harness-serve` runs as a standalone daemon paired with `--pair <code>` (BYO servers or single-slot containers).
- **Topology 3 — Pooled Multi-Slot Supervisor Launch**: container PID 1 is Go `harness-supervisor`, spawning/suspending multiple `bubblewrap` + UserNS + private `0600` UDS `harness-serve` slots inside a fixed host container.

## 3. Open-Source Three-Layer Boundary

1. **Upstream Business Platform + Desktop UI**: owns business workflows, billing, and custom UX; integrates strictly via neutral OpenAPI + WebSocket contracts.
2. **Open-Source Orchestration Layer (`harness-sandbox` = Go `harness-control` + Go `harness-supervisor`)**: zero proprietary platform assumptions; works out of the box with vanilla `@deepseek-ai/dsh`.
3. **Read-Only Plugin Overlays (Open-Source L1 `harness-mesh` + External L2 Enterprise Overlays)**: mounted read-only at `/opt/harness/overlay` to add DeviceNet networking, headless control, or optional enterprise integrations.
