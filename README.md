# harness-sandbox

This repository is the execution side of the Harness open-source matrix: its main program is `harness-supervisor`, which runs isolated application instances (sandboxes) on a server on behalf of `harness-control`.

> For the overall vision, glossary, layer map, and cross-repo design iron laws, see [`WORLD.md`](../harness/WORLD.md).

## What Is in This Repo

- **`harness-supervisor` (main program)** — PID-1 multi-slot Go supervisor (`cmd/harness-supervisor`, `internal/supervisor/*`) implementing the versioned southbound executor contract (`github.com/FusionSync/harness-control/pkg/southbound/v1`).
- **`harness-inner-bwrap` (helper for inner isolation)** — Pure-Go argv rewriter (`cmd/harness-inner-bwrap`, `internal/innerbwrap`) that masks inner credentials and Gatekeeper UDS paths before exec'ing `bwrap`.
- **Slot runtime images** — Container Dockerfile (`runtime/base/Dockerfile`), zero-dependency `fd3` bootstrap (`runtime/serve/bootstrap.mjs`), neutral base Cordis patch (`runtime/base/cordis.base.yml`), overlay manifest schema (`runtime/overlay/`), and overlay packager wrapper (`scripts/pack-mesh-overlay.mjs`) consuming `@harness-mesh/*` from `../harness-mesh` without copying source.
- **Deploy packages** — Full-stack Docker Compose (`deploy/docker/docker-compose.yml` + single-port `nginx.conf` + official Tailscale `derper` + `harness-control` with `HARNESS_MODULE_COMPUTE=true` + PostgreSQL 16 + Redis 7 + `harness-supervisor`), Kubernetes Helm chart (`deploy/helm/harness-sandbox/`), and Linux security profiles (`deploy/k8s/security/`).

## What This Repo Is Not (Boundaries First)

`harness-sandbox` is **execution only** (analogous to Kubernetes `kubelet`). It deliberately does **not** contain:

- Its own control plane, REST API server, or database tables (owned by the single master control program [`harness-control`](../harness-control), which enables compute orchestration via `HARNESS_MODULE_COMPUTE=true`).
- A second web console (all UI, including conditional Instances and Hosts pages, lives in `harness-control`'s `/console`).
- Source copies of `@harness-mesh/*` plugins or DeviceNet transport code (owned by [`harness-mesh`](../harness-mesh) and [`devicenet`](../devicenet); slots consume built/packed `@harness-mesh/*` overlay bundles).

## Position in the Harness Matrix

```mermaid
flowchart TB
  subgraph Control["Master Control Program"]
    HC["harness-control<br/>Core Connectivity + Optional Compute Module<br/>(HARNESS_MODULE_COMPUTE=true) + pkg/southbound/v1"]
  end

  subgraph Mesh["L2 Reference Interconnect"]
    HM["harness-mesh (@harness-mesh/*)<br/>Gatekeeper PEP + Remote Plugins + dsh domain"]
  end

  subgraph Peer["Endpoint Connectivity"]
    DN["devicenet (npm)<br/>LAN / WebRTC / DERP + E2E"]
    DERP["Tailscale derper<br/>DERP Relay + STUN"]
  end

  subgraph Exec["Execution Side Only (this repo)"]
    HS["harness-sandbox<br/>harness-supervisor (implements pkg/southbound/v1)<br/>+ harness-inner-bwrap + Runtime Images + Compose/Helm"]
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
| **Depends on** | [`harness-control`](../harness-control) | Imports `github.com/FusionSync/harness-control/pkg/southbound/v1` (currently via temporary local `replace` in `go.mod` until tagged). Implements `/v1/slots`, `/v1/slots/{id}`, `/v1/slots/{id}/drain`, `/v1/slots/{id}/proxy/*`, `/v1/slots/{id}/control/{action}`, `/v1/capacity`, `/v1/metrics`, `/healthz`, `/readyz`. |
| **Depends on** | [`harness-mesh`](../harness-mesh) | Slot runtime overlays bundle `@harness-mesh/*` (including optional `@harness-mesh/headless-control`) built/packed from `../harness-mesh` via `scripts/pack-mesh-overlay.mjs` (zero source copy). |
| **Indirect peer** | [`devicenet`](../devicenet) | Consumed inside running slots via `@harness-mesh/devicenet`; never imported by Go code here. |
| **Depended on by** | *None in the Harness matrix* | Top-level execution runtime and full-stack deployment leaf. |

## 5-Minute Quick Start

### 1. Build and Test `harness-supervisor` and `harness-inner-bwrap`

```bash
CGO_ENABLED=0 go build ./cmd/harness-supervisor ./cmd/harness-inner-bwrap
go test -race -count=1 ./...
go test -tags attack -race -count=1 ./test/attack/...
```

### 2. Pack `@harness-mesh/*` Slot Overlay (from Sibling `../harness-mesh`)

```bash
node scripts/pack-mesh-overlay.mjs --out /tmp/harness-mesh-slot-overlay.tar.gz
```

### 3. Run the Full Elastic Cloud-Host Stack with Docker Compose

Single-port Nginx (`:8080` -> `/console`, `/v1/*`, `/v1/signal/ws`, `/derp`) + official Tailscale `derper` + `harness-control` (`HARNESS_MODULE_COMPUTE=true`) + PostgreSQL 16 + Redis 7 + `harness-supervisor`:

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
- Sibling repositories: [`harness/WORLD.md`](../harness/WORLD.md), [`harness-control`](../harness-control), [`harness-mesh`](../harness-mesh), [`devicenet`](../devicenet).
