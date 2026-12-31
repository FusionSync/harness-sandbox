# harness-account

> L1 开源 DSH 插件（host + client）· 状态：**契约预留，Stage 4A 实施** · 总览见 [../README.md](../README.md)

## 单一职责

`MeshAccountProvider` 默认实现，三种来源任选其一：① `harness-control` 设备码配对（OIDC Device Flow 或 `--pair <code>`）；② 无头注入（监听 `harness/credentials-injected`，云沙箱 / 托管智能体）；③ 静态配置（自建测试）。

## 输入 / 输出契约

提供服务 `ctx.meshAccount`；发出事件 `mesh/account-changed`（`MeshPrincipal | null`）。

## 允许依赖

`harness-shared`。

## 禁止

- 依赖任何企业私有包；出现私有平台名、私有服务名或私有事件名。
- 反向依赖下游 harness-* 包（依赖方向见总览图）。
- 在云端无头模式下携带 UI 产物到 host 入口。

## 验收清单（开发 / 测试模型）

- [ ] 三种来源切换与 token 刷新单测
- [ ] 未登录时 `whenSignedIn` 下挂载的 effect 不运行、登出即释放
