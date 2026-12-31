# harness-account

> L1 open-source DSH plugin (host + client) · Overview: [../README.md](../README.md)

## Responsibility

Default `MeshAccountProvider` supporting three credential sources: (1) one-time pairing codes against `harness-control` (`/v1/pair/start` and `/v1/pair/exchange`), (2) headless credential injection (`harness/credentials-injected`), and (3) static configuration for standalone deployments.

## Contracts

Provides `ctx.meshAccount` and emits `mesh/account-changed` (`MeshPrincipal | null`).

## Allowed Dependencies

`harness-shared`.

## Constraints

- Zero proprietary dependencies or platform-specific identifiers.
- Effects mounted under `whenSignedIn` do not run while signed out and dispose immediately on sign-out.
