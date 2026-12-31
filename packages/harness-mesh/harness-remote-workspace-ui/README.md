# harness-remote-workspace-ui

> L1 开源 DSH 插件（client）· 状态：**契约预留，Stage 4A 实施** · 总览见 [../README.md](../README.md)

## 单一职责

远程工作区 UI：DSH 原生 slot + 原生 DOM，不引入 UI 框架。

## 输入 / 输出契约

仅注册 DSH slot；数据经 `ConnectionRpcProtocol` 调 host 侧插件。

## 允许依赖

`harness-shared`。

## 禁止

- 依赖任何企业私有包；出现私有平台名、私有服务名或私有事件名。
- 反向依赖下游 harness-* 包（依赖方向见总览图）。
- 在云端无头模式下携带 UI 产物到 host 入口。

## 验收清单（开发 / 测试模型）

- [ ] slot 注册与卸载无泄漏
