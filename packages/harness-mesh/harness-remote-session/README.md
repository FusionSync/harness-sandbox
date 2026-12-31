# harness-remote-session

> L1 开源 DSH 插件（host）· 状态：**契约预留，Stage 4A 实施** · 总览见 [../README.md](../README.md)

## 单一职责

跨设备远程会话（经 `harness-devicenet` 通道访问对端 DSH 会话）。

## 输入 / 输出契约

本机 client↔host RPC 通道可自由命名；跨设备只走 `harness-gatekeeper` v2 协议。

## 允许依赖

`harness-devicenet`、`harness-shared`。

## 禁止

- 依赖任何企业私有包；出现私有平台名、私有服务名或私有事件名。
- 反向依赖下游 harness-* 包（依赖方向见总览图）。
- 在云端无头模式下携带 UI 产物到 host 入口。

## 验收清单（开发 / 测试模型）

- [ ] 双机（或双实例）远程会话收发与断线重连用例
