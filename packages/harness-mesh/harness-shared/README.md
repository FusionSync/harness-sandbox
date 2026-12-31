# harness-shared

> L1 开源 DSH 插件（host + client）· 状态：**契约预留，Stage 4A 实施** · 总览见 [../README.md](../README.md)

## 单一职责

全部中立契约的唯一来源：`MeshAccountProvider`、`ControlPlaneAdapter`、`whenSignedIn`、无头控制事件载荷、`RuntimeState`；以及可复用的业务中立工具：`ConnectionRpcProtocol`（仅依赖 DSH 原生 `ctx.connection`）、会话父子链 lineage（仅依赖 cordis `Context` 与 DSH 会话事件）、`device-identity`（仅依赖 Node 内置模块）。

## 输入 / 输出契约

契约文件 [`src/contracts.ts`](src/contracts.ts)（仅签名，已冻结）。

## 允许依赖

仅 DSH 原生 API 与 Node 内置模块；**不得依赖任何其他 harness-* 包**。

## 禁止

- 依赖任何企业私有包；出现私有平台名、私有服务名或私有事件名。
- 反向依赖下游 harness-* 包（依赖方向见总览图）。
- 在云端无头模式下携带 UI 产物到 host 入口。

## 验收清单（开发 / 测试模型）

- [ ] 契约类型编译通过且与 `pkg/sdk/meshv1` 字段一致（Stage 3A 夹具比对）
- [ ] `ConnectionRpcProtocol` / lineage / device-identity 单测
