# AGENTS.md — Contributor & AI Agent Rules for `fusion-supervisor`

> **Start here**: Read [`WORLD.md`](../fusion/WORLD.md) (GitHub: [`https://github.com/FusionSync/fusion/blob/main/WORLD.md`](https://github.com/FusionSync/fusion/blob/main/WORLD.md)) first for the Fusion matrix vision, glossary, layer map, and cross-repo design iron laws.

This repository is the **generic execution side** of the Fusion open-source matrix: its main program is `fusion-supervisor`, which runs arbitrary isolated application instances (sandboxes) on a server on behalf of `fusion-control`, driven by versioned runtime profiles (`profiles/v1`).

## What Is in This Repo

- **`fusion-supervisor` (main program)** — PID-1 multi-slot generic executor (`cmd/fusion-supervisor`, `internal/supervisor/*`).
- **`profiles/v1`** — Versioned runtime profile schema (`profile.schema.json`), Go types, YAML/JSON loader, validator, and profile registry.
- **`fusion-inner-bwrap` (helper for inner isolation)** — Generic inner `bwrap` secret-masking wrapper (`cmd/fusion-inner-bwrap`, `internal/innerbwrap`).
- **Generic base runtime & examples** — `runtime/base/Dockerfile`, `runtime/serve/bootstrap.mjs`, and `examples/profiles/static-web/`.
- **Deploy packages** — `deploy/docker/` (Nginx + Tailscale `derper` + `fusion-control` + PostgreSQL 16 + Redis 7 + `fusion-supervisor`), `deploy/helm/fusion-supervisor/`, and `deploy/k8s/`.

## 1. Repository Scope Boundary

- **In scope**: `fusion-supervisor`, `fusion-inner-bwrap`, `profiles/v1` runtime profile schema/loader, southbound executor implementation of `github.com/FusionSync/fusion-control/pkg/southbound/v1`, slot isolation (`bubblewrap`, `pasta`, cgroups, seccomp/AppArmor), storage fencing (`.fusion-lock.json`), profile-driven mount mapping/ingress/health-checks/secret-delivery/redaction, generic base image and example profile (`examples/profiles/static-web`), and Docker Compose / Helm deployment packages.
- **Out of scope**: Any control plane, database schema/migrations, user/node/policy management, web console, or client SDKs (owned by `fusion-control`). Any application-specific code, profiles, or plugins (for example, DSH plugins, `profiles/dsh.yaml`, and the DSH slot image are owned by `dsh-harness-mesh`).

## 2. Hard Prohibitions

1. **Zero application-specific code in `fusion-supervisor` core**: Never hardcode DSH (or any other specific application's paths, arguments, env vars, credentials filenames, or cookie regexes) in `cmd/`, `internal/`, `profiles/`, `runtime/`, `examples/`, or `test/`. (`TestRepositorySanitizationClean` enforces zero `dsh`/`DSH` tokens in core code.)
2. **No second control plane, no database, no second console**: Never add SQL migrations, GORM/Gin control servers, or console SPAs to `fusion-supervisor`.
3. **Never copy `@fusionsync/dsh-*` or other application source here**: Application profiles and derived slot images belong in their own repositories.
4. **Never import `fusion-control/internal/**`**: Only import public contracts (`github.com/FusionSync/fusion-control/pkg/southbound/v1`, plus `pkg/sdk/{controlv1,meshv1}` in integration tests).
5. **Security red lines**:
   - Never run containers or slots as root (`UID 1000:1000` only; no `runAsUser: 0`).
   - Never mount host `/proc` or `/var/run/docker.sock`.
   - Never pass slot tokens in `argv`, `env`, or persistent disk files (`fd3` memory pipe or `0600` tmpfs files under `/run/fusion/slot/` only).
   - Never bypass `.fusion-lock.json` epoch fencing or storage-root traversal checks.
6. **100% American English**: Zero CJK characters anywhere in this repository. Zero private/company keywords.

## 3. Build, Test, and Live Verification

```bash
# 1. Format, vet, static build
test -z "$(gofmt -l .)"
go vet ./...
CGO_ENABLED=0 go build ./cmd/fusion-supervisor ./cmd/fusion-inner-bwrap

# 2. Unit, profile schema, supervisor contract, and live fusion-control + fusion-supervisor contract tests
go test -race -count=1 ./...

# 3. Stage 2 security attack suite
go test -tags attack -race -count=1 ./test/attack/...

# 4. Sanitization & Compose validation
go test -v -count=1 -run TestRepositorySanitizationClean ./test/contract/...
docker compose -f deploy/docker/docker-compose.yml config >/dev/null

# 5. Live fullstack E2E (generic static-web profile + external DSH profile from ../dsh-harness-mesh)
node scripts/verify-fullstack-e2e.mjs
```

## 4. Commit and Workflow Rules

- **Local commits only**: Never run `git push` or create remote repositories unless explicitly instructed by the repository owner.
- **Author / Committer identity**: `Ryan Carter <fusyn.top@gmail.com>`.
- **Commit messages**: Conventional commits in clear American English.
