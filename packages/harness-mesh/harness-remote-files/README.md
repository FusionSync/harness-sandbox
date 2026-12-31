# harness-remote-files

> L1 open-source DSH plugin (host) · Overview: [../README.md](../README.md)

## Responsibility

Cross-device remote filesystem browsing, uploads, downloads, and archive streaming over `harness-devicenet` and `harness-gatekeeper`.

## Contracts

Uses `ConnectionRpcProtocol` locally and `harness-gatekeeper` v2 channels across peers.

## Allowed Dependencies

`harness-devicenet`, `harness-shared`.

## Constraints

- Zero proprietary dependencies or platform-specific identifiers.
