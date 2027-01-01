# ARCHITECTURE_DIRECTORY.md — Repository Map & Package Boundaries

> Current architecture specification: [ARCHITECTURE.md](ARCHITECTURE.md)
> Contributor & AI agent rules: [AGENTS.md](AGENTS.md)
> Umbrella vision: [`WORLD.md`](https://github.com/FusionSync/fusion/blob/main/WORLD.md)

---

## 1. Repository Purpose

This repository is the **generic execution side** of the Fusion open-source matrix: its main program is `fusion-supervisor`, which runs arbitrary isolated application instances (sandboxes) on a server on behalf of `fusion-control`, driven by versioned runtime profiles (`profiles/v1`).

- **Main program**: `fusion-supervisor` (`cmd/fusion-supervisor`, `internal/supervisor/*`) implementing `github.com/FusionSync/fusion-control/pkg/southbound/v1`.
- **Runtime profile schema**: `profiles/v1/` (versioned Go types, JSON Schema, YAML/JSON loader, validator, and profile registry).
- **Helper for inner isolation**: `fusion-inner-bwrap` (`cmd/fusion-inner-bwrap`, `internal/innerbwrap`).
- **Generic base runtime & examples**: `runtime/` (generic base Dockerfile, optional `bootstrap.mjs`) and `examples/profiles/static-web/`.
- **Deploy packages**: `deploy/` (full-stack Compose with Nginx + Tailscale `derper` + `fusion-control` + PostgreSQL 16 + Redis 7 + `fusion-supervisor`, Helm chart, and K8s seccomp/AppArmor profiles).

Control-plane code, database tables, `/console`, SDKs, and OpenAPI specs live in [`fusion-control`](https://github.com/FusionSync/fusion-control). Application-specific profiles and derived slot images (such as DSH) live in their respective application repositories (e.g. [`dsh-harness-mesh`](https://github.com/FusionSync/dsh-harness-mesh)).

---

## 2. Directory Layout

```text
fusion-supervisor/
├── README.md                              Role, quick start, and matrix relationships
├── ARCHITECTURE.md                        Profile-driven slot lifecycle, isolation layers & Mermaid diagrams
├── AGENTS.md                              Scope boundaries, prohibitions, verification & commit rules
├── ARCHITECTURE_DIRECTORY.md              This repository map
├── go.mod / go.sum                        Go 1.23 (imports fusion-control/pkg/southbound/v1)
│
├── cmd/                                   Execution binaries only
│   ├── fusion-supervisor/main.go          PID-1 multi-slot generic executor
│   └── fusion-inner-bwrap/main.go         Inner sandbox secret-masking bwrap wrapper
│
├── profiles/
│   └── v1/                                Versioned runtime profile schema (Go types + profile.schema.json + YAML loader)
│
├── examples/
│   └── profiles/
│       └── static-web/                    Generic zero-dependency HTTP server example profile
│
├── internal/
│   ├── pkg/                               Shared leaf packages (secret, lifecycle, clock, ids, metrics)
│   ├── innerbwrap/                        Pure argv rewriter masking /run/fusion & profile paths
│   └── supervisor/                        Multi-slot executor implementing pkg/southbound/v1
│       ├── config/                        Env/file configuration loader (FUSION_PROFILES_DIR, FUSION_DEFAULT_PROFILE)
│       ├── logredact/                     Baseline + per-profile slot log secret redaction
│       ├── metrics/                       Prometheus metrics exposition
│       ├── storage/                       Profile-driven mount resolver & .fusion-lock.json fencing
│       ├── probe/                         Kernel capability probe (L0/L1/L2/L3, R1/R2)
│       ├── sandbox/                       Outer bwrap argv builder + pasta netns support
│       ├── procs/                         Process group spawner, reaper & tree killer
│       ├── resources/                     Cgroup v2 delegation & userspace watchdog
│       ├── slot/                          Profile-driven slot state machine, fd3/file secrets, health checks, idle judge
│       ├── proxy/                         HTTP/SSE/WS reverse proxy to slot UDS or TCP ingress
│       └── api/                           Southbound v1 HTTP server (/v1/slots*, /v1/capacity, /v1/metrics)
│
├── runtime/                               Generic base runtime Dockerfile & optional fd3 bootstrap.mjs
├── deploy/
│   ├── docker/                            Nginx (:8080) + derper + fusion-control + PG16 + Redis 7 + supervisor
│   ├── helm/fusion-supervisor/            Kubernetes Helm chart (KEDA, PDB, L0/L1 profiles)
│   └── k8s/                               Seccomp, AppArmor & sysctl profiles
├── scripts/
│   └── verify-fullstack-e2e.mjs           Cross-repo E2E (static-web & external DSH profile <-> fusion-control <-> fusion-supervisor)
├── test/
│   ├── attack/                            Stage 2 security attack suite (-tags attack)
│   └── contract/                          Southbound v1, live control+supervisor, packaging & sanitization suites
└── docs/
    ├── adr/                               Architecture Decision Records (0001–0005)
    └── history/                           Archived pre-split stage specifications (01–10)
```
