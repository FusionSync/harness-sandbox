# harness-shared

> L1 open-source DSH plugin (host + client) · Overview: [../README.md](../README.md)

## Responsibility

Single source of truth for neutral mesh contracts: `MeshAccountProvider`, `ControlPlaneAdapter`, `whenSignedIn`, headless-control event payloads, `RuntimeState`, plus reusable platform-agnostic utilities (`ConnectionRpcProtocol`, session lineage tracker, and Ed25519 `device-identity`).

## Contracts

Frozen contract definitions live in [`src/contracts.ts`](src/contracts.ts).

## Allowed Dependencies

Vanilla DSH APIs and Node built-in modules only. Must not depend on any other `harness-*` package.

## Constraints

- Zero proprietary dependencies, platform names, service prefixes, or internal domains.
- Never import downstream `harness-*` packages.
- Never bundle client UI assets into cloud headless host entrypoints.
