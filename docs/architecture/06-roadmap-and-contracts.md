# 06 — Repository Contracts & Multi-Stage Roadmap

> Historical roadmap. For the final v2 architecture and 6-table schema, see [10-v2-clean-6table-and-extensible-policy-spec.md](10-v2-clean-6table-and-extensible-policy-spec.md).

## 1. Permanent Separation of Concerns

| Repository / Layer | Open-Source Scope | Deliverables | Boundary Contract |
|---|---|---|---|
| **`harness-sandbox`** | **100% open-source & business-neutral** | Go `harness-control` v2 (Gin + GORM + PostgreSQL 16 + `goose/v3` + `go-redis/v9` + `gorilla/websocket`)<br>Go `harness-supervisor` (PID-1 multi-slot bwrap supervisor)<br>Docker Compose & Helm assets | **Northbound**: clean 7-group REST API (`api/openapi/control-v1.yaml`) + `/v1/mesh/devicenet/*` wire protocol.<br>**Southbound**: `pkg/sdk/supervisorv1` + private `0600` UDS `gatekeeper.sock` + `fd3` secret handoff. |
| **`packages/harness-mesh/*`** | **Open-source L1 DSH plugin suite** | 9 TypeScript ESM packages + deterministic overlay tarball bundler | Depends only on vanilla DSH APIs and `harness-shared`. Communicates with `harness-control` strictly via `meshv1` and `/v1/nodes/*`. |
| **Upstream Business Platforms (External)** | Optional L2 overlays / callers | Business workflows, custom UIs, enterprise SSO/IdP | Sync external identities via `PUT /v1/users/external`, push policy rules via `POST /v1/policies`, and hold our UUIDv7 references. |

## 2. Phased Delivery History

- **Stage 1**: `v2` 3-channel multiplexed protocol, embedded `Gatekeeper` PEP, and `harness-headless-control`.
- **Stage 2**: Go PID-1 `harness-supervisor`, outer/inner `bubblewrap` isolation, `0600` UDS, `fd3` secrets, and `.harness-lock.json` fencing.
- **Stage 3 & 4**: Unified control plane, `packages/harness-mesh` 9-package L1 plugin suite, reproducible overlay bundler, and 3-layer fullstack E2E.
- **v2 Clean Architecture Refactor (Current)**: Replaced hand-rolled infrastructure with PostgreSQL 16 + GORM + `goose/v3` + Gin + `go-redis/v9` + `gorilla/websocket` + `jwt/v5` + `bcrypt` + UUIDv7, distilled schema to 6 tables, focused on fixed-container multi-isolated DSH hosts, and introduced the dynamically extensible Policy Center with Ed25519 signed tickets.
