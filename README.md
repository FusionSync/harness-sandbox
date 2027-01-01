# fusion-supervisor

This repository is the execution side of the Fusion open-source matrix: its main program is `fusion-supervisor`, which runs isolated application instances (sandboxes) on a server on behalf of `fusion-control`.

> For the overall vision, glossary, layer map, and cross-repo design iron laws, see [`WORLD.md`](../fusion/WORLD.md) (GitHub: [`https://github.com/FusionSync/fusion/blob/main/WORLD.md`](https://github.com/FusionSync/fusion/blob/main/WORLD.md)).

## What Is in This Repo

- **`fusion-supervisor` (main program)** — PID-1 multi-slot Go supervisor (`cmd/fusion-supervisor`, `internal/supervisor/*`) implementing the versioned southbound executor contract (`github.com/FusionSync/fusion-control/pkg/southbound/v1`).
- **`fusion-inner-bwrap` (helper for inner isolation)** — Pure-Go argv rewriter (`cmd/fusion-inner-bwrap`, `internal/innerbwrap`) that masks inner credentials and Gatekeeper UDS paths before exec'ing `bwrap`.
- **Slot runtime images** — Container Dockerfile (`runtime/base/Dockerfile`), zero-dependency `fd3` bootstrap (`runtime/serve/bootstrap.mjs`), neutral base Cordis patch (`runtime/base/cordis.base.yml`), overlay manifest schema (`runtime/overlay/`), and overlay packager wrapper (`scripts/pack-mesh-overlay.mjs`) consuming `@fusionsync/dsh-*` from `../dsh-harness-mesh` without copying source.
- **Deploy packages** — Full-stack Docker Compose (`deploy/docker/docker-compose.yml` + single-port `nginx.conf` + official Tailscale `derper` + `fusion-control` with `FUSION_MODULE_COMPUTE=true` + PostgreSQL 16 + Redis 7 + `fusion-supervisor`), Kubernetes Helm chart (`deploy/helm/fusion-supervisor/`), and Linux security profiles (`deploy/k8s/security/`).

## What This Repo Is Not (Boundaries First)

`fusion-supervisor` is **execution only** (analogous to Kubernetes `kubelet`). It deliberately does **not** contain:

- Its own control plane, REST API server, or database tables (owned by the single master control program [`fusion-control`](../fusion-control), which enables compute orchestration via `FUSION_MODULE_COMPUTE=true`).
- A second web console (all UI, including conditional Instances and Hosts pages, lives in `fusion-control`'s `/console`).
- Source copies of `@fusionsync/dsh-*` plugins or DeviceNet transport code (owned by [`dsh-harness-mesh`](../dsh-harness-mesh) and [`devicenet`](../devicenet); slots consume built/packed `@fusionsync/dsh-*` overlay bundles).

## Position in the Fusion Matrix

```mermaid
flowchart TB
  subgraph Control["Master Control Program"]
    HC["fusion-control<br/>Core Connectivity + Optional Compute Module<br/>(FUSION_MODULE_COMPUTE=true) + pkg/southbound/v1"]
  end

  subgraph Mesh["L2 Reference Interconnect"]
    HM["dsh-harness-mesh (@fusionsync/dsh-*)<br/>Gatekeeper PEP + Remote Plugins + dsh domain"]
  end

  subgraph Peer["Endpoint Connectivity"]
    DN["devicenet (npm)<br/>LAN / WebRTC / DERP + E2E"]
    DERP["Tailscale derper<br/>DERP Relay + STUN"]
  end

  subgraph Exec["Execution Side Only (this repo)"]
    HS["fusion-supervisor<br/>fusion-supervisor (implements pkg/southbound/v1)<br/>+ fusion-inner-bwrap + Runtime Images + Compose/Helm"]
  end

  HM --> HC
  HM --> DN
  DN <--> DERP
  HC -->|drives slots via pkg/southbound/v1| HS
  HS -->|implements pkg/southbound/v1| HC
  HS -->|bundles overlay packages| HM
```

## Relationships

| Direction | Repository / Component | Contract |
|---|---|---|
| **Depends on** | [`fusion-control`](../fusion-control) | Imports `github.com/FusionSync/fusion-control/pkg/southbound/v1` (currently via temporary local `replace` in `go.mod` until tagged). Implements `/v1/slots`, `/v1/slots/{id}`, `/v1/slots/{id}/drain`, `/v1/slots/{id}/proxy/*`, `/v1/slots/{id}/control/{action}`, `/v1/capacity`, `/v1/metrics`, `/healthz`, `/readyz`. |
| **Depends on** | [`dsh-harness-mesh`](../dsh-harness-mesh) | Slot runtime overlays bundle `@fusionsync/dsh-*` (including optional `@fusionsync/dsh-headless-control`) built/packed from `../dsh-harness-mesh` via `scripts/pack-mesh-overlay.mjs` (zero source copy). |
| **Indirect peer** | [`devicenet`](../devicenet) | Consumed inside running slots via `@fusionsync/dsh-devicenet`; never imported by Go code here. |
| **Depended on by** | *None in the Fusion matrix* | Top-level execution runtime and full-stack deployment leaf. |

## 5-Minute Quick Start

### 1. Build and Test `fusion-supervisor` and `fusion-inner-bwrap`

```bash
CGO_ENABLED=0 go build ./cmd/fusion-supervisor ./cmd/fusion-inner-bwrap
go test -race -count=1 ./...
go test -tags attack -race -count=1 ./test/attack/...
```

### 2. Pack `@fusionsync/dsh-*` Slot Overlay (from Sibling `../dsh-harness-mesh`)

```bash
node scripts/pack-mesh-overlay.mjs --out /tmp/dsh-mesh-slot-overlay.tar.gz
```

### 3. Run the Full Elastic Cloud-Host Stack with Docker Compose

Single-port Nginx (`:8080` -> `/console`, `/v1/*`, `/v1/signal/ws`, `/derp`) + official Tailscale `derper` + `fusion-control` (`FUSION_MODULE_COMPUTE=true`) + PostgreSQL 16 + Redis 7 + `fusion-supervisor`:

```bash
docker compose -f deploy/docker/docker-compose.yml up --build
```

Open `http://127.0.0.1:8080/console/` to initialize the admin user and manage Instances, Hosts, Nodes, Relays, and Policies in one console.

## Documentation Map

- [`ARCHITECTURE.md`](ARCHITECTURE.md) — internal layering, isolation profiles, DSH mount-kind mapping, invariants, and Mermaid sequence diagrams.
- [`AGENTS.md`](AGENTS.md) — mandatory engineering rules, forbidden concepts, verification commands, and commit hygiene.
- [`ARCHITECTURE_DIRECTORY.md`](ARCHITECTURE_DIRECTORY.md) — directory layout and package dependency map.
- [`docs/adr/`](docs/adr/README.md) — Architecture Decision Records.
- [`docs/history/`](docs/history/README.md) — archived pre-split design and stage notes.
- Sibling repositories: [`fusion/WORLD.md`](../fusion/WORLD.md) ([GitHub](https://github.com/FusionSync/fusion/blob/main/WORLD.md)), [`fusion-control`](../fusion-control), [`dsh-harness-mesh`](../dsh-harness-mesh), [`devicenet`](../devicenet).
