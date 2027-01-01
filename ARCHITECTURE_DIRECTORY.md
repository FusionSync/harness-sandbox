# ARCHITECTURE_DIRECTORY.md — Repository Map & Package Boundaries

> Current architecture specification: [ARCHITECTURE.md](ARCHITECTURE.md)
> Contributor & AI agent rules: [AGENTS.md](AGENTS.md)
> Umbrella vision: [../harness/WORLD.md](../harness/WORLD.md)

---

## 1. Repository Purpose

This repository is the execution side of the Harness open-source matrix: its main program is `harness-supervisor`, which runs isolated application instances (sandboxes) on a server on behalf of `harness-control`.

- **Main program**: `harness-supervisor` (`cmd/harness-supervisor`, `internal/supervisor/*`) implementing `github.com/FusionSync/harness-control/pkg/southbound/v1`.
- **Helper for inner isolation**: `harness-inner-bwrap` (`cmd/harness-inner-bwrap`, `internal/innerbwrap`).
- **Slot runtime images**: `runtime/` (multi-stage Dockerfile, `bootstrap.mjs`, `cordis.base.yml`, overlay protocol schema).
- **Deploy packages**: `deploy/` (full-stack Compose with Nginx + Tailscale `derper` + `harness-control` + PostgreSQL 16 + Redis 7 + `harness-supervisor`, Helm chart, and K8s seccomp/AppArmor profiles).

Control-plane code, database tables, `/console`, SDKs, and OpenAPI specs live in [`../harness-control`](../harness-control). TypeScript DSH mesh plugins live in [`../harness-mesh`](../harness-mesh).

---

## 2. Directory Layout

```text
harness-sandbox/
├── README.md                              Role, quick start, and matrix relationships
├── ARCHITECTURE.md                        Slot lifecycle, isolation layers, mount profile & Mermaid diagrams
├── AGENTS.md                              Scope boundaries, prohibitions, verification & commit rules
├── ARCHITECTURE_DIRECTORY.md              This repository map
├── go.mod / go.sum                        Go 1.23 (imports harness-control/pkg/southbound/v1)
│
├── cmd/                                   Execution binaries only
│   ├── harness-supervisor/main.go         PID-1 multi-slot sandbox executor
│   └── harness-inner-bwrap/main.go        Inner sandbox secret-masking bwrap wrapper
│
├── internal/
│   ├── pkg/                               Shared leaf packages (secret, lifecycle, clock, ids, metrics)
│   ├── innerbwrap/                        Pure argv rewriter masking inner credentials & UDS paths
│   └── supervisor/                        Multi-slot executor implementing pkg/southbound/v1
│       ├── config/                        Env/file configuration loader
│       ├── logredact/                     Slot log secret redaction
│       ├── metrics/                       Prometheus metrics exposition
│       ├── storage/                       DSH mount profile, safe mount resolver & .harness-lock.json fencing
│       ├── probe/                         Kernel capability probe (L0/L1/L2/L3, R1/R2)
│       ├── sandbox/                       Outer bwrap argv builder + pasta netns support
│       ├── procs/                         Process group spawner, reaper & tree killer
│       ├── resources/                     Cgroup v2 delegation & userspace watchdog
│       ├── slot/                          Slot state machine, fd3 secret pipe, 4-signal idle judge
│       ├── proxy/                         HTTP/SSE/WS reverse proxy to 0600 Gatekeeper UDS
│       └── api/                           Southbound v1 HTTP server (/v1/slots*, /v1/capacity, /v1/metrics)
│
├── runtime/                               Slot runtime Dockerfile, bootstrap.mjs, cordis.base.yml & overlay schema
├── deploy/
│   ├── docker/                            Nginx (:8080) + derper + harness-control + PG16 + Redis 7 + supervisor
│   ├── helm/harness-sandbox/              Kubernetes Helm chart (KEDA, PDB, L0/L1 profiles)
│   └── k8s/                               Seccomp, AppArmor & sysctl profiles
├── scripts/
│   ├── pack-mesh-overlay.mjs              Packs @harness-mesh/* overlay from ../harness-mesh (zero source copy)
│   └── verify-fullstack-e2e.mjs           Cross-repo E2E (harness-mesh <-> harness-control <-> harness-supervisor)
├── test/
│   ├── attack/                            Stage 2 security attack suite (-tags attack)
│   └── contract/                          Southbound v1, live control+supervisor, packaging & sanitization suites
└── docs/
    ├── adr/                               Architecture Decision Records (0001–0004)
    └── history/                           Archived pre-split stage specifications (01–10)
```
