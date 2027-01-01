# Docker Compose Full-Stack Deployment

`docker-compose.yml` launches the complete single-port elastic cloud-host stack:

- **Nginx** (`:8080`) — single entry port routing `/console`, `/v1/*`, `/v1/signal/ws`, and `/derp`.
- **Official Tailscale `derper`** — DERP relay behind Nginx (`/derp`) plus UDP STUN (`:3478`).
- **`harness-control`** — single master control program running with `HARNESS_MODULE_COMPUTE=true`.
- **PostgreSQL 16** & **Redis 7** — persistent state, partitioned connection audits, and distributed leases/presence.
- **`harness-supervisor`** — non-root (`1000:1000`), `read_only: true` PID-1 multi-slot executor implementing `pkg/southbound/v1`.

## Quick Start

```bash
docker compose -f deploy/docker/docker-compose.yml up --build
```

Then open `http://127.0.0.1:8080/console/`.
