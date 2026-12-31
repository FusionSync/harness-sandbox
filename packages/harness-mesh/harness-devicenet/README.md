# harness-devicenet

> L1 open-source DSH plugin (host) · Overview: [../README.md](../README.md)

## Responsibility

DeviceNet host runtime handling Ed25519 challenge-signature registration, live WebSocket signaling, keepalive heartbeats with `409` boot-generation recovery, dynamic ICE/TURN/Relay fetching, and the default `ControlPlaneAdapter` (`createHttpControlPlaneAdapter(ctx.meshAccount)`).

## Contracts

Provides `ctx.meshControlPlane` (if not supplied by an overlay) and `ctx.meshDeviceNetwork`. Supports both `/v1/mesh` and `/client` wire prefixes.

## Allowed Dependencies

`harness-shared`.

## Constraints

- Zero proprietary dependencies or platform-specific identifiers.
- Wire payloads match `pkg/sdk/meshv1` byte-for-byte across `/v1/mesh` and `/client`.
