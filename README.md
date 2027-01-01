# fusion-supervisor

This repository is the **generic execution side** of the Fusion open-source matrix: its main program is `fusion-supervisor`, a multi-slot executor that runs **any** isolated application instance (web services, DSH, Jupyter, code-server, CLI tools, or AI agents) on a server on behalf of `fusion-control`, driven entirely by versioned **Runtime Profiles** (`profiles/v1`).

> For the overall vision, glossary, layer map, and cross-repo design iron laws, see [`WORLD.md`](https://github.com/FusionSync/fusion/blob/main/WORLD.md).

## What Is in This Repo

- **`fusion-supervisor` (main program)** — PID-1 multi-slot Go executor (`cmd/fusion-supervisor`, `internal/supervisor/*`) implementing the versioned southbound executor contract (`github.com/FusionSync/fusion-control/pkg/southbound/v1`). Its core contains **zero application-specific code**; runtime profiles describe what runs in each slot.
- **Versioned Runtime Profile Schema (`profiles/v1`)** — Go types, embedded JSON Schema (`profiles/v1/profile.schema.json`), YAML/JSON loader, and validator defining entry command/args, working dir, env & secret references, generic mount-kind mapping, Unix/TCP ingress, HTTP/socket/exec health checks, fd3/tmpfs-file secret delivery, inner-sandbox masked paths, log redaction rules, resource defaults, and idle-suspend timeouts.
- **`fusion-inner-bwrap` (helper for inner isolation)** — Pure-Go argv rewriter (`cmd/fusion-inner-bwrap`, `internal/innerbwrap`) that masks `/run/fusion` plus any profile-declared sensitive paths (`FUSION_INNER_BWRAP_MASKS`) before exec'ing `bwrap`.
- **Generic base runtime image & example profile** — Application-agnostic container Dockerfile (`runtime/base/Dockerfile`), optional zero-dependency `fd3` bootstrap (`runtime/serve/bootstrap.mjs`), and a ready-to-run generic example profile (`examples/profiles/static-web/`).
- **Deploy packages** — Full-stack Docker Compose (`deploy/docker/docker-compose.yml` + single-port `nginx.conf` + official Tailscale `derper` + `fusion-control` with `FUSION_MODULE_COMPUTE=true` + PostgreSQL 16 + Redis 7 + `fusion-supervisor`), Kubernetes Helm chart (`deploy/helm/fusion-supervisor/`), and Linux security profiles (`deploy/k8s/security/`).

## What This Repo Is Not (Boundaries First)

`fusion-supervisor` is **generic execution only** (analogous to Kubernetes `kubelet`). It deliberately does **not** contain:

- Its own control plane, REST API server, or database tables (owned by the single master control program [`fusion-control`](https://github.com/FusionSync/fusion-control), which enables compute orchestration via `FUSION_MODULE_COMPUTE=true`).
- A second web console (all UI, including conditional Instances and Hosts pages, lives in `fusion-control`'s `/console`).
- Application-specific workloads, profiles, or plugin code (each application repo owns its own `fusion.supervisor/v1` profile and derived slot image—for example, [`dsh-harness-mesh`](https://github.com/FusionSync/dsh-harness-mesh) owns `profiles/dsh.yaml` and `runtime/Dockerfile`).

## Position in the Fusion Matrix

```mermaid
flowchart TB
  subgraph Control["Master Control Program"]
    HC["fusion-control<br/>Core Connectivity + Optional Compute Module<br/>(FUSION_MODULE_COMPUTE=true) + pkg/southbound/v1"]
  end

  subgraph Apps["Application Profiles & Derived Images (e.g. L2)"]
    HM["dsh-harness-mesh (@fusionsync/dsh-*)<br/>profiles/dsh.yaml + runtime/Dockerfile"]
    OTHER["Any Other Workload<br/>Jupyter / code-server / Web Service / CLI"]
  end

  subgraph Peer["Endpoint Connectivity"]
    DN["devicenet (npm)<br/>LAN / WebRTC / DERP + E2E"]
    DERP["Tailscale derper<br/>DERP Relay + STUN"]
  end

  subgraph Exec["Generic Execution Side Only (this repo)"]
    HS["fusion-supervisor<br/>Generic Multi-Slot Executor (profiles/v1)<br/>+ fusion-inner-bwrap + Base Image + Compose/Helm"]
  end

  HM --> HC
  HM --> DN
  HM -.provides profile & derived image.-> HS
  OTHER -.provides profile & derived image.-> HS
  DN <--> DERP
  HC -->|drives slots via pkg/southbound/v1 (profile name)| HS
  HS -->|implements pkg/southbound/v1| HC
```

## Relationships

| Direction | Repository / Component | Contract |
|---|---|---|
| **Depends on** | [`fusion-control`](https://github.com/FusionSync/fusion-control) | Imports `github.com/FusionSync/fusion-control/pkg/southbound/v1` (`v0.1.0+`). Implements `/v1/slots`, `/v1/slots/{id}`, `/v1/slots/{id}/drain`, `/v1/slots/{id}/proxy/*`, `/v1/slots/{id}/control/{action}`, `/v1/capacity`, `/v1/metrics`, `/healthz`, `/readyz`. |
| **Depended on by** | [`dsh-harness-mesh`](https://github.com/FusionSync/dsh-harness-mesh) & any application profile repo | Application repos author `fusion.supervisor/v1` runtime profiles (loaded via `FUSION_PROFILES_DIR`) and optionally build derived container images `FROM fusion-supervisor/runtime`. |
| **Zero dependency on** | `dsh-harness-mesh`, `devicenet` | `fusion-supervisor` core Go code has zero references to any specific workload. |

## 5-Minute Quick Start

### 1. Build and Test `fusion-supervisor` and `fusion-inner-bwrap`

```bash
CGO_ENABLED=0 go build ./cmd/fusion-supervisor ./cmd/fusion-inner-bwrap
go test -race -count=1 ./...
go test -tags attack -race -count=1 ./test/attack/...
```

#### Local Multi-Repo Development (`go.work`)

By default, `go.mod` resolves the published `github.com/FusionSync/fusion-control` module tag (`v0.1.0+`). When co-developing `fusion-supervisor` alongside a local checkout of `fusion-control`, create an untracked `go.work` file in your parent workspace directory (never commit `go.work` into the repo):

```bash
# Run from the parent directory containing both repos:
go work init ./fusion-control ./fusion-supervisor
```

### 2. Load External Runtime Profiles

Point `fusion-supervisor` at one or more profile directories (or files) using `FUSION_PROFILES_DIR` (colon-separated on Linux/macOS):

```bash
export FUSION_PROFILES_DIR="/opt/fusion/profiles:/path/to/my-app/profiles"
export FUSION_DEFAULT_PROFILE="static-web"
```

See [`examples/profiles/README.md`](examples/profiles/README.md) for the bundled `static-web` example profile and [`profiles/v1/profile.schema.json`](profiles/v1/profile.schema.json) for the complete schema.

### 3. Run the Full Elastic Cloud-Host Stack with Docker Compose

Single-port Nginx (`:8080` -> `/console`, `/v1/*`, `/v1/signal/ws`, `/derp`) + official Tailscale `derper` + `fusion-control` (`FUSION_MODULE_COMPUTE=true`) + PostgreSQL 16 + Redis 7 + `fusion-supervisor`:

```bash
docker compose -f deploy/docker/docker-compose.yml up --build
```

Open `http://127.0.0.1:8080/console/` to initialize the admin user and launch instances specifying any loaded runtime profile (e.g. `static-web`).

## Documentation Map

- [`ARCHITECTURE.md`](ARCHITECTURE.md) — internal layering, runtime profile schema, generic mount-kind mapping, invariants, and Mermaid sequence diagrams.
- [`AGENTS.md`](AGENTS.md) — mandatory engineering rules, forbidden concepts, verification commands, and commit hygiene.
- [`ARCHITECTURE_DIRECTORY.md`](ARCHITECTURE_DIRECTORY.md) — directory layout and package dependency map.
- [`examples/profiles/README.md`](examples/profiles/README.md) — authoring and loading external `fusion.supervisor/v1` runtime profiles.
- [`docs/adr/`](docs/adr/README.md) — Architecture Decision Records (including [ADR-0005](docs/adr/0005-generic-executor-with-runtime-profiles.md)).
- [`docs/history/`](docs/history/README.md) — archived pre-split design and stage notes.
- Sibling repositories: [`fusion/WORLD.md`](https://github.com/FusionSync/fusion/blob/main/WORLD.md), [`fusion-control`](https://github.com/FusionSync/fusion-control), [`dsh-harness-mesh`](https://github.com/FusionSync/dsh-harness-mesh), [`devicenet`](https://github.com/FusionSync/devicenet).
