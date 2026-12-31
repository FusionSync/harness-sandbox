# harness-gatekeeper

> L1 开源 DSH 插件（host）· 状态：**契约预留，Stage 4A 实施** · 总览见 [../README.md](../README.md)

## 单一职责

槽位唯一入口：v2 优先级虚拟通道分帧与 8MB 断线重放、四步流水线透传原生 `/api/*` 与 `/sidebar/*`；Direct 入口支持 **UDS**（`HARNESS_GATEKEEPER_SOCKET`，监听后 `chmod 0600`）；角色 `owner` / `app_locked` / `guest` / **`supervisor`**（独立 token，仅限 `direct-uds` 传输，放行 `/internal/control/*` 并在转发时注入内存 internal token）；token 来源优先 fd3（`globalThis[Symbol.for('harness.secrets')]`）。

## 输入 / 输出契约

协议标识首选 `harness.dsh.v2`，握手协商保留旧标识；校验由 `harness-control` 签名的 `X-Harness-Role*` 头。

## 允许依赖

`harness-shared`。

## 禁止

- 依赖任何企业私有包；出现私有平台名、私有服务名或私有事件名。
- 反向依赖下游 harness-* 包（依赖方向见总览图）。
- 在云端无头模式下携带 UI 产物到 host 入口。

## 验收清单（开发 / 测试模型）

- [ ] 既有 v2 帧协议与断线重放回归全绿
- [ ] UDS 入口 + supervisor 角色 ACL 用例：app_locked 调 `terminal/*`、`settings/*` 返回 403
