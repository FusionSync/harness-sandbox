# ARCHITECTURE_DIRECTORY.md — Repository Map & Package Boundaries

> Authoritative v2 specification: [docs/architecture/10-v2-clean-6table-and-extensible-policy-spec.md](docs/architecture/10-v2-clean-6table-and-extensible-policy-spec.md)
> Supervisor & runtime isolation specification: [docs/architecture/08-stage2-supervisor-and-fullstack-oss-spec.md](docs/architecture/08-stage2-supervisor-and-fullstack-oss-spec.md)

---

## 1. Repository Purpose

`harness-sandbox` is a 100% open-source, platform-neutral middleware suite for DeviceNet peer networking and fixed-container multi-isolated DSH sandboxes:

1. **`harness-control` (v2 Control Plane)**: 6-table PostgreSQL 16 schema (`users`, `nodes`, `relay_endpoints`, `connection_records`, `instances`, `policy_rules`) managed via GORM + embedded `goose/v3` migrations, Gin + `validator/v10` 7-group REST API, `go-redis/v9` distributed leases/locks/presence, `gorilla/websocket` signaling, dynamic TURN/Relay issuer, and an extensible Policy Center with Ed25519 signed tickets.
2. **`harness-supervisor` & `harness-inner-bwrap` (Slot Supervisor)**: Go PID 1 running multiple `bubblewrap`-isolated DSH slots inside a fixed host container with `0600` Gatekeeper UDS, `fd3` memory-only secrets, and `.harness-lock.json` fencing.
3. **`packages/harness-mesh/*` (L1 Open-Source DSH Plugin Suite)**: 9 modular TypeScript ESM packages + deterministic overlay tarball packager for vanilla `@deepseek-ai/dsh`.

**Zero-Proprietary-Coupling Red Line**: No proprietary platform names, internal plugin prefixes, company domains, or hardcoded credentials may appear anywhere in this repository (enforced by CI via `TestRepositorySanitizationClean`).

---

## 2. Directory Layout

```text
harness-sandbox/
├── README.md                              Quickstart, API groups, and verification commands
├── ARCHITECTURE_DIRECTORY.md              This repository map
├── go.mod / go.sum                        Go 1.23 + mature open-source infrastructure stack
├── migrations/                            Embedded goose/v3 versioned SQL migrations (single schema source of truth)
│   ├── embed.go                           //go:embed postgres/*.sql and sqlite/*.sql
│   ├── postgres/00001_initial_schema.sql  PostgreSQL 16 6-table DDL (with partitioned connection_records)
│   └── sqlite/00001_initial_schema.sql    Pure-Go SQLite parity DDL for tests and standalone dev
│
├── cmd/                                   Thin executable entrypoints (wiring only)
│   ├── harness-control/main.go            Unified v2 control plane
│   ├── harness-supervisor/main.go         PID-1 multi-slot sandbox supervisor
│   └── harness-inner-bwrap/main.go        Inner sandbox secret-masking bwrap wrapper
│
├── pkg/sdk/                               Public Go wire-protocol contracts & net/http clients
│   ├── controlv1/                         v2 control-plane DTOs & HTTP client
│   ├── meshv1/                            DeviceNet 10-endpoint wire protocol (/v1/mesh & /client)
│   └── supervisorv1/                      Supervisor slot ensure/drain/revoke/capacity DTOs & client
│
├── internal/
│   ├── pkg/                               Shared leaf packages (secret, lifecycle, clock, ids, metrics)
│   ├── innerbwrap/                        Pure argv rewriter masking inner DSH credentials & UDS paths
│   ├── supervisor/                        Multi-slot host supervisor
│   │   ├── config/                        Env/file configuration loader
│   │   ├── logredact/                     Slot log secret redaction
│   │   ├── metrics/                       Prometheus metrics exposition
│   │   ├── storage/                       Safe mount resolver + .harness-lock.json fencing lock
│   │   ├── probe/                         Kernel capability probe (L0/L1/L2/L3, R1/R2)
│   │   ├── sandbox/                       Outer bwrap argv builder + pasta netns support
│   │   ├── procs/                         Process group spawner, reaper & tree killer
│   │   ├── resources/                     Cgroup v2 delegation & userspace watchdog
│   │   ├── slot/                          Slot state machine, fd3 secret pipe, idle suspend & manager
│   │   ├── proxy/                         HTTP/SSE/WS reverse proxy to 0600 Gatekeeper UDS
│   │   └── api/                           Supervisor northbound HTTP API
│   └── control/                           v2 unified control plane
│       ├── config/                        Config loader (Postgres/SQLite, Redis, JWT, relay key, compat, extension toggles)
│       ├── i18n/                          Extensible go-i18n/v2 Catalog (core en/zh-CN + dynamic extension catalog registration)
│       ├── store/                         GORM 6-table models (UUIDv7), goose/v3 opener, AES-256-GCM cipher
│       ├── lease/                         go-redis/v9 Lua atomic leases, distributed locks, presence & pairing
│       ├── auth/                          Standalone setup/login/password (bcrypt + jwt/v5), users & external sync
│       ├── policy/                        Pure domain-agnostic Policy Engine, DomainHandler hooks, empty Registry & Ed25519 ticket signer
│       ├── ice/                           Relay endpoint CRUD & dynamic coturn HMAC-SHA1 ICE builder
│       ├── signal/                        gorilla/websocket signaling hub with JWT channel tokens
│       ├── mesh/                          Ed25519 node registry (archive-only), signaling, audit & "mesh" policy module
│       ├── instance/                      Generic HostRegistry, pluggable ProviderRegistry, CAS epoch, WakeHook & "compute" policy module
│       ├── extensions/dsh/                Pluggable DSH extension ("dsh" policy + callbacks, en/zh-CN catalog, sandbox_slot provider)
│       └── api/                           Gin + validator/v10 7-group REST API + compat mount + proxy
│
├── packages/harness-mesh/                 9-package L1 TypeScript DSH plugin suite & bundle packager
├── runtime/                               Container Dockerfiles, bootstrap.mjs, neutral base patch & overlay schema
├── deploy/                                Docker Compose (PG16 + Redis 7 + Control + Supervisor), Helm & K8s profiles
├── api/openapi/                           OpenAPI 3.1 specs (control-v1.yaml & supervisor-v1.yaml)
├── scripts/verify-fullstack-e2e.mjs       3-layer cross-language E2E (TS mesh <-> Go control <-> Go supervisor)
├── test/                                  Contract, packaging, OpenAPI alignment & security attack suites
└── docs/architecture/                     Architecture specifications (01–10)
```

---

## 3. Core Dependency & Quality Invariants

1. **Schema single source of truth**: All database DDL changes live in `migrations/{postgres,sqlite}/*.sql` and execute via `goose/v3`. Never use `GORM AutoMigrate` in production.
2. **Nodes are never hard-deleted**: Deleting an instance or archiving a node transitions `nodes.status = 'archived'` while severing live WebSocket and proxy sessions.
3. **Zero DB foreign key between `instances` and `nodes`**: `instances.node_id` has a partial unique index (`WHERE node_id IS NOT NULL`) and is auto-backfilled when a node registers with `instance_id`, enabling sub-second `WakeHook` dialing without lock coupling.
4. **Live OpenAPI alignment**: `TestOpenAPIControlV1LiveGinRouteAlignment` introspects `gin.Engine.Routes()` directly and asserts 100% bijective route and DTO parity with `api/openapi/control-v1.yaml`.
5. **Full-stack verification**: CI verifies `gofmt`, `go vet`, static `CGO_ENABLED=0` builds, full `go test -race ./...`, real **PostgreSQL 16 + Redis 7** integration tests, TypeScript build/typecheck/reproducible overlay bundling, 3-layer fullstack E2E, `docker compose config`, and zero-private-term sanitization.
