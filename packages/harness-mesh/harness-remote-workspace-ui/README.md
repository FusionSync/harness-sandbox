# harness-remote-workspace-ui

> L1 open-source DSH plugin (client) · Overview: [../README.md](../README.md)

## Responsibility

Remote workspace folder picker and sidebar tags built with vanilla DOM and native DSH UI slots (zero third-party UI framework).

## Contracts

Registers DSH UI slots and communicates with host plugins over `ConnectionRpcProtocol`.

## Allowed Dependencies

`harness-shared`.

## Constraints

- Zero proprietary dependencies; clean disposal on slot unmount.
