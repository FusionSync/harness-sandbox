# harness-headless-control

> L1 开源 DSH 插件（host）· 状态：**契约预留，Stage 4A 实施** · 总览见 [../README.md](../README.md)

## 单一职责

云沙箱 / 托管智能体的无头控制面（L1 中立部分）：`/internal/control/{auth,runtime-state,drain,sessions/:id/bootstrap}`、token 鉴权（fd3 优先）、runtime-tracker（**修复 B1**：按会话汇总 `activeTerminals`）、会话 bootstrap 的 JSON 持久化与父子会话继承、`present_files` 工具。业务字段解释由企业私有桥接插件（L2）订阅事件完成。

## 输入 / 输出契约

事件 `harness/credentials-injected`、`harness/session-bootstrapped`（`pluginContext` 不透明）；服务 `ctx.harnessSessionContext.resolve(sessionId)`；`runtime-state` 形状见 `RuntimeState`。auth 入口直接驱动 `harness-account`。

## 允许依赖

`harness-shared`、`harness-account`。

## 禁止

- 依赖任何企业私有包；出现私有平台名、私有服务名或私有事件名。
- 反向依赖下游 harness-* 包（依赖方向见总览图）。
- 在云端无头模式下携带 UI 产物到 host 入口。

## 验收清单（开发 / 测试模型）

- [ ] runtime-state 四字段正确（含终端长任务场景）
- [ ] drain 幂等；bootstrap 持久化不落 SQLite
