# harness-devicenet-panel

> L1 开源 DSH 插件（client）· 状态：**契约预留，Stage 4A 实施** · 总览见 [../README.md](../README.md)

## 单一职责

设备面板（**唯一重写项**，预计 600~900 行）：DSH 原生 `ctx.slots.register('sidebar.panellist' / 'main')` + 原生 DOM + DSH 设计变量；数据经 `ConnectionRpcProtocol` 调 `harness-devicenet`。企业桌面端可在 L2 用同一 slot key 覆盖。

## 输入 / 输出契约

slot key：`sidebar.panellist`、`main`。

## 允许依赖

`harness-shared`。

## 禁止

- 依赖任何企业私有包；出现私有平台名、私有服务名或私有事件名。
- 反向依赖下游 harness-* 包（依赖方向见总览图）。
- 在云端无头模式下携带 UI 产物到 host 入口。

## 验收清单（开发 / 测试模型）

- [ ] 设备列表 / 在线状态 / suspended 待机标记 / 点击唤醒交互
