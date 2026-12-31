# harness-devicenet

> L1 开源 DSH 插件（host）· 状态：**契约预留，Stage 4A 实施** · 总览见 [../README.md](../README.md)

## 单一职责

设备网络运行时：基于 MIT `devicenet` SDK（libp2p TCP、circuit-relay-v2、werift WebRTC、Make-Before-Break 升级）完成注册、选路、P2P/Relay 直连；内置 `meshReporter`（终端 register/heartbeat/close，409 代际重注册）；`ControlPlaneAdapter` 默认实现 `createHttpControlPlaneAdapter(ctx.meshAccount)`，可被 `ctx.meshControlPlane` 覆盖。

## 输入 / 输出契约

提供服务 `ctx.meshControlPlane`（若外部未提供）与 `ctx.meshDeviceNetwork`；`pathPrefix` 支持 `/v1/mesh` 与 `/client`。

## 允许依赖

`harness-shared`、`devicenet`（零原生模块）。

## 禁止

- 依赖任何企业私有包；出现私有平台名、私有服务名或私有事件名。
- 反向依赖下游 harness-* 包（依赖方向见总览图）。
- 在云端无头模式下携带 UI 产物到 host 入口。

## 验收清单（开发 / 测试模型）

- [ ] 对 `harness-control` 内存后端的注册 → 设备列表 → 信令 → 直连端到端用例
- [ ] `/client` 前缀与 `/v1/mesh` 前缀请求体逐字节一致
