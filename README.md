# harness-sandbox

**Open-source DeviceNet mesh control plane, fixed-container multi-isolated DSH sandbox supervisor, extensible policy engine, and DSH plugin suite.**

`harness-sandbox` v2 is built on a battle-tested Go 1.23 infrastructure stack (**GORM + PostgreSQL 16 + `goose/v3` versioned SQL migrations + Gin + `validator/v10` + `go-redis/v9` + `golang-jwt/jwt/v5` + `bcrypt` + `gorilla/websocket` + UUIDv7**) paired with modular TypeScript ESM plugins (`packages/harness-mesh/*`). It is strictly open-source and platform-agnostic: anyone can pair vanilla `@deepseek-ai/dsh` with these components to run an encrypted peer mesh and multi-isolated DSH sandboxes with zero proprietary dependencies.

| Component | Stack | Summary |
|---|---|---|
| **`harness-control` (v2 Control Plane)** | PostgreSQL 16 (pure-Go SQLite for tests/local dev), `goose/v3`, `GORM`, `Gin`, `go-redis/v9`, `gorilla/websocket` | Minimal 6-table schema (`users`, `nodes`, `relay_endpoints`, `connection_records`, `instances`, `policy_rules`); retired nodes are archived (`status='archived'`) and never hard-deleted; zero-FK `instances.node_id` loose coupling with sub-second Click-to-Wake (`WakeHook`); dynamically extensible Policy Capability Registry + Ed25519 signed policy tickets |
| **`harness-supervisor` (Slot Supervisor)** | Go PID 1 + `bubblewrap` + `0600` UDS + `fd3` memory-only secrets | Multi-isolated DSH slots inside a fixed host container, `.harness-lock.json` CAS epoch fencing, single-entry Gatekeeper UDS, zero-false-kill idle suspend, sub-2s forced revocation |
| **`packages/harness-mesh/*` (L1 Plugin Suite)** | TypeScript ESM (9 packages + reproducible overlay packager) | Open-source DSH plugins for device pairing, Ed25519 challenge-register, WebSocket signaling, Gatekeeper PEP, headless control, and remote sessions/files |
| **`sdks/python` & `sdks/node` (Client SDKs)** | Python 3.10+ (`httpx` + `pydantic` v2) & Node.js 20+ TypeScript (dual ESM/CJS, zero runtime deps) | Production-grade, strongly typed client SDKs with 1:1 coverage across all 7 `harness-control` v2 business API groups, typed errors, and `Accept-Language` (`en-US` / `zh-CN`) support |

---

## Quick Start

### 1. Docker Compose (PostgreSQL 16 + Redis 7 + Control + Supervisor)

```sh
docker compose -f deploy/docker/docker-compose.yml up --build

# Optional local coturn TURN relay
docker compose -f deploy/docker/docker-compose.yml --profile turn up --build
```

Initialize the first local administrator (subsequent calls lock with `409 Conflict`):

```sh
curl -sS -X POST http://127.0.0.1:8080/v1/auth/setup \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"ChangeMe123!","displayName":"Platform Admin"}'
```

### 2. Local Static Binaries (Embedded SQLite Dev Mode or PostgreSQL 16 + Redis 7)

```sh
CGO_ENABLED=0 go build -o ./bin/harness-control ./cmd/harness-control
CGO_ENABLED=0 go build -o ./bin/harness-supervisor ./cmd/harness-supervisor
CGO_ENABLED=0 go build -o ./bin/harness-inner-bwrap ./cmd/harness-inner-bwrap

# Standalone zero-external-DB dev run (pure-Go SQLite + embedded goose migrations)
./bin/harness-control

# Production run (PostgreSQL 16 + Redis 7)
HARNESS_CONTROL_DB_DRIVER=postgres \
HARNESS_CONTROL_DB_DSN="postgres://harness:password@127.0.0.1:5432/harness?sslmode=disable" \
HARNESS_CONTROL_REDIS_URL="redis://127.0.0.1:6379/0" \
./bin/harness-control

# Pure base mode (mesh + compute + domain-agnostic policy only, DSH extension disabled)
HARNESS_ENABLE_DSH_EXTENSION=false ./bin/harness-control
```

---

## Layered Capability-Module & Extension Architecture

`harness-control` keeps its policy engine strictly domain-agnostic and cleanly separates built-in modules from pluggable extensions:

1. **Pure Policy Base (`internal/control/policy`)**: starts with an empty capability registry, enforces priority ACL (`admin=100 > external=50 > owner=10`), Deny-Overrides, expiration, condition intersection, and explicit-domain Ed25519 ticket signing via `DomainHandler` callbacks (`ValidateRule`, `Evaluate`, `EnrichTicket`).
2. **Core Modules (`internal/control/mesh`, `internal/control/instance`)**: each module registers its own capability catalog (`mesh`, `compute`) and `DomainHandler` callbacks; `instance` uses a generic `ProviderRegistry` with zero hardcoded `dsh-home` mounts.
3. **Pluggable Extensions & Runtime Plugins (`internal/control/extensions/dsh`, `POST /v1/policy/capabilities`)**: all DSH/Supervisor semantics (`dsh` capabilities, `dshDomainHandler`, embedded `en`/`zh-CN` labels, and `SandboxSlotProvider`) live in `internal/control/extensions/dsh` (toggled via `HARNESS_ENABLE_DSH_EXTENSION`, default `true`). External plugins (such as `registerDshPolicyCapabilities` in `packages/harness-mesh/harness-gatekeeper`) can also dynamically register domains at runtime.

---

## REST API Surface (7 Clean Business Groups)

Machine-readable OpenAPI 3.1 contract: [`api/openapi/control-v1.yaml`](api/openapi/control-v1.yaml) (verified in CI against live Gin routes with 100% bijective coverage):

1. **Auth**: `GET /v1/auth/setup-status`, `POST /v1/auth/setup`, `POST /v1/auth/login`, `GET /v1/auth/me`, `PUT /v1/auth/password`
2. **Users**: `GET|POST /v1/users`, `GET|PATCH /v1/users/:id`, `POST /v1/users/:id/reset-password`, `PUT /v1/users/external`
3. **Nodes & DeviceNet**: `GET /v1/nodes`, `GET|PATCH /v1/nodes/:id`, `POST /v1/nodes/:id/archive`, `POST /v1/pair/{start,exchange}`, `GET /v1/signal/ws`, `/v1/mesh/devicenet/{challenge,register,endpoints,ready,token,ice_servers,signal,close,devices,audit/report}` (with optional `/client` compat mount)
4. **Relays**: `GET|POST /v1/relays`, `PATCH|DELETE /v1/relays/:id`
5. **Connections**: `GET /v1/connections`, `POST /v1/connections/report`
6. **Instances & Hosts**: `GET|POST /v1/instances`, `GET|DELETE /v1/instances/:id`, `POST /v1/instances/:id/{start,suspend,stop}`, `ANY /v1/instances/:id/proxy/*path`, `GET /v1/hosts`, `POST /v1/hosts/{register,heartbeat}`
7. **Policies**: `GET|POST /v1/policies`, `PATCH|DELETE /v1/policies/:id`, `GET|POST /v1/policy/capabilities`, `POST /v1/policy/ticket`

---

## Client SDKs

Official, strongly typed client SDKs mirror all 7 `harness-control` v2 business API domains (`auth`, `users`, `nodes`, `relays`, `connections`, `instances`, `policies`) and support per-client and per-call `Accept-Language` localization (`en-US` / `zh-CN`):

- **Python SDK** ([`sdks/python/`](sdks/python/README.md)) — package `harness-control-sdk` (import `harness_control`), built on `httpx` and `pydantic` v2 with both synchronous (`HarnessClient`) and asynchronous (`AsyncHarnessClient`) clients for FastAPI, Django, and async workers.
- **Node.js / TypeScript SDK** ([`sdks/node/`](sdks/node/README.md)) — package `@harness-sandbox/control-sdk`, dual ESM + CJS + `.d.ts` output using native Node 20+ `fetch` with zero runtime dependencies for Electron desktop apps, plugins, and TypeScript backends.

---

## Verification & Testing

```sh
# 1. Full Go vet & race test suite (SQLite + Supervisor + Contracts + Live Gin-OpenAPI Alignment)
go vet ./...
go test -race -count=1 ./...

# 2. Real PostgreSQL 16 + Redis 7 integration tests with race detector
TEST_POSTGRES_DSN="postgres://harness:harness@127.0.0.1:5432/harness?sslmode=disable" \
TEST_REDIS_URL="redis://127.0.0.1:6379/0" \
go test -v -race -count=1 ./internal/control/store/... ./internal/control/lease/... ./internal/control/api/...

# 3. TypeScript mesh plugin typecheck, reproducible bundle, M1-M4 & 3-layer fullstack E2E
node packages/harness-mesh/scripts/build-and-typecheck.mjs
node packages/harness-mesh/scripts/verify-harness-mesh-fullstack.mjs
node scripts/verify-fullstack-e2e.mjs

# 4. Python & Node.js client SDK tests (unit + live E2E against harness-control)
CGO_ENABLED=0 go build -o /tmp/harness-control ./cmd/harness-control
pip install -e "sdks/python[dev]"
HARNESS_CONTROL_BIN=/tmp/harness-control pytest sdks/python/tests
(cd sdks/node && npm ci && npm run typecheck && npm run build && HARNESS_CONTROL_BIN=/tmp/harness-control npm test)
rm -f /tmp/harness-control
```

---

## Documentation

- [**10 — v2 Clean 6-Table PostgreSQL Architecture & Extensible Policy Center Spec**](docs/architecture/10-v2-clean-6table-and-extensible-policy-spec.md) *(authoritative v2 spec)*
- [**ARCHITECTURE_DIRECTORY.md**](ARCHITECTURE_DIRECTORY.md) — repository map, package boundaries, and contracts
- [**api/openapi/control-v1.yaml**](api/openapi/control-v1.yaml) & [**api/openapi/supervisor-v1.yaml**](api/openapi/supervisor-v1.yaml)
- [**migrations/postgres/00001_initial_schema.sql**](migrations/postgres/00001_initial_schema.sql) — canonical PostgreSQL 16 goose schema
- [**08 — Supervisor Multi-Slot Isolation & Fullstack OSS Spec**](docs/architecture/08-stage2-supervisor-and-fullstack-oss-spec.md)
- [**packages/harness-mesh/README.md**](packages/harness-mesh/README.md)
