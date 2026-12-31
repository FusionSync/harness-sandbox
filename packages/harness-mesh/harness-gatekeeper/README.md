# harness-gatekeeper

> L1 open-source DSH plugin (host) · Overview: [../README.md](../README.md)

## Responsibility

Single-entry slot Gatekeeper PEP: v2 priority multiplexed virtual channels with 8 MiB disconnect replay buffer, transparent forwarding for `/api/*` and `/sidebar/*`, `0600` Unix domain socket direct ingress (`HARNESS_GATEKEEPER_SOCKET`), role-based ACL (`owner`, `app_locked`, `guest`, `supervisor`), and `fd3` memory-only secret loading (`globalThis[Symbol.for('harness.secrets')]`).

## Contracts

Prefers protocol ID `harness.dsh.v2` while supporting legacy handshake negotiation. Enforces signed scope headers and `Set-Cookie` stripping across proxied responses.

## Allowed Dependencies

`harness-shared`.

## Constraints

- Zero proprietary dependencies or platform-specific identifiers.
- `supervisor` role is strictly restricted to local `direct-uds` transport.
