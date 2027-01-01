# ADR-0004: Single-Port Nginx + Official Tailscale `derper` Full-Stack Compose Topology

- **Status**: Accepted
- **Date**: 2027-01-01

## Context

Operators deploying the full elastic cloud-host stack locally or on a single server need one public HTTP(S) entry port serving the web console, control REST API, real-time signaling WebSocket, instance proxy, and DERP relay without juggling multiple ports or custom relay binaries.

## Decision

`deploy/docker/docker-compose.yml` wires six services behind a single-port **Nginx** reverse proxy (`:8080`):
- `/console` -> `harness-control:8080`
- `/v1/signal/ws` -> `harness-control:8080` (WebSocket upgrade)
- `/v1/*` -> `harness-control:8080` (REST + instance HTTP/WS data-plane proxy)
- `/derp` -> official Tailscale `derper` (`:8080` HTTP upgrade behind Nginx, plus UDP STUN on `:3478`)
- Backing infrastructure: `postgres:16-alpine`, `redis:7-alpine`, `harness-control` (`HARNESS_MODULE_COMPUTE=true`), and `harness-supervisor` (non-root UID 1000, `read_only: true`).

## Consequences

- **Positive**: Out-of-the-box single-port local and server deployment with real DERP relaying, PostgreSQL 16 persistence, Redis 7 leases, and multi-slot execution.
