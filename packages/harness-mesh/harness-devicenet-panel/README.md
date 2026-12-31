# harness-devicenet-panel

> L1 open-source DSH plugin (client) · Overview: [../README.md](../README.md)

## Responsibility

Zero-framework native DOM Devices management panel (`sidebar.panellist` / `main` slots) using DSH CSS design tokens to display peer status, standby/waking cloud sandboxes, one-time pairing codes, and Click-to-Wake controls.

## Contracts

Registers `sidebar.panellist` and `main` slots and calls `harness-devicenet` over `ConnectionRpcProtocol`.

## Allowed Dependencies

`harness-shared`.

## Constraints

- Zero proprietary dependencies; L2 overlays may override the same slot keys.
