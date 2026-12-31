# harness-remote-session

> L1 open-source DSH plugin (host) · Overview: [../README.md](../README.md)

## Responsibility

Cross-device remote DSH sessions routed over `harness-devicenet` and `harness-gatekeeper` v2 multiplexed channels.

## Contracts

Local client-to-host calls use `ConnectionRpcProtocol`; cross-device traffic strictly uses the `harness-gatekeeper` v2 protocol.

## Allowed Dependencies

`harness-devicenet`, `harness-shared`.

## Constraints

- Zero proprietary dependencies or platform-specific identifiers.
