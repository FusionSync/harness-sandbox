# AGENTS.md — Contributor & AI Agent Rules for `fusion-supervisor`

> **Start here**: Read [`WORLD.md`](../fusion/WORLD.md) (GitHub: [`https://github.com/FusionSync/fusion/blob/main/WORLD.md`](https://github.com/FusionSync/fusion/blob/main/WORLD.md)) first for the Fusion matrix vision, glossary, layer map, and cross-repo design iron laws.

This repository is the execution side of the Fusion open-source matrix: its main program is `fusion-supervisor`, which runs isolated application instances (sandboxes) on a server on behalf of `fusion-control`.

## What Is in This Repo

- **`fusion-supervisor` (main program)** — PID-1 multi-slot executor (`cmd/fusion-supervisor`, `internal/supervisor/*`).
- **`fusion-inner-bwrap` (helper for inner isolation)** — Inner `bwrap` secret-masking wrapper (`cmd/fusion-inner-bwrap`, `internal/innerbwrap`).
- **Slot runtime images** — `runtime/base/Dockerfile`, `runtime/serve/bootstrap.mjs`, `runtime/base/cordis.base.yml`, `runtime/overlay/`.
- **Deploy packages** — `deploy/docker/` (Nginx + Tailscale `derper` + `fusion-control` + PostgreSQL 16 + Redis 7 + `fusion-supervisor`), `deploy/helm/fusion-supervisor/`, and `deploy/k8s/`.

## 1. Repository Scope Boundary

- **In scope**: `fusion-supervisor`, `fusion-inner-bwrap`, southbound executor implementation of `github.com/FusionSync/fusion-control/pkg/southbound/v1`, slot isolation (`bubblewrap`, `pasta`, cgroups, seccomp/AppArmor), storage fencing (`.fusion-lock.json`), DSH slot mount profile (`app-home -> /home/sandbox/.dsh`), runtime images, and Docker Compose / Helm deployment packages.
- **Out of scope**: Any control plane, database schema/migrations, user/node/policy management, web console, or client SDKs (owned by `fusion-control`). Any TypeScript mesh plugin source code (owned by `dsh-harness-mesh`).

## 2. Hard Prohibitions

1. **No second control plane, no database, no second console**: Never add SQL migrations, GORM/Gin control servers, or console SPAs to `fusion-supervisor`.
2. **Never copy `@fusionsync/dsh-*` source here**: Always consume `@fusionsync/dsh-*` by building/packing from `../dsh-harness-mesh` (or published npm tarballs) via `scripts/pack-mesh-overlay.mjs`.
3. **Never import `fusion-control/internal/**`**: Only import public contracts (`github.com/FusionSync/fusion-control/pkg/southbound/v1`, plus `pkg/sdk/{controlv1,meshv1}` in integration tests).
4. **Security red lines**:
   - Never run containers or slots as root (`UID 1000:1000` only; no `runAsUser: 0`).
   - Never mount host `/proc` or `/var/run/docker.sock`.
   - Never pass slot tokens in `argv`, `env`, or on-disk files (`fd3` memory pipe only).
   - Never bypass `.fusion-lock.json` epoch fencing or storage-root traversal checks.
5. **100% American English**: Zero CJK characters anywhere in this repository. Zero private/company keywords.

## 3. Build, Test, and Live Verification

```bash
# 1. Format, vet, static build
test -z "$(gofmt -l .)"
go vet ./...
CGO_ENABLED=0 go build ./cmd/fusion-supervisor ./cmd/fusion-inner-bwrap

# 2. Unit, supervisor contract, and live fusion-control + fusion-supervisor contract tests
go test -race -count=1 ./...

# 3. Stage 2 security attack suite
go test -tags attack -race -count=1 ./test/attack/...

# 4. Sanitization & Compose validation
go test -v -count=1 -run TestRepositorySanitizationClean ./test/contract/...
docker compose -f deploy/docker/docker-compose.yml config >/dev/null

# 5. Optional overlay bundle pack from sibling ../dsh-harness-mesh
node scripts/pack-mesh-overlay.mjs --out /tmp/dsh-mesh-slot-overlay.tar.gz
```

## 4. Commit and Workflow Rules

- **Local commits only**: Never run `git push` or create remote repositories unless explicitly instructed by the repository owner.
- **Author / Committer identity**: `Ryan Carter <fusyn.top@gmail.com>`.
- **Commit messages**: Conventional commits in clear American English.
