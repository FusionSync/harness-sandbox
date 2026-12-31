# packages/harness-mesh — L1 开源 DSH 插件套件（Stage 4）

`harness-mesh` 是「四层乐高」中的 **L1**：一组装在**原版 `@deepseek-ai/dsh` 0.2.x（L0）**之上的开源插件，让社区用户无需任何私有组件即可获得设备互联、远程会话/文件/工作区、云沙箱无头控制与休眠唤醒。企业私有叠加包（L2）只能**订阅事件 / 替换服务实现**，不得反向修改 L1。

> 状态：**目录与契约预留**。各包的 `package.json`、源码与测试由 Gemini Carbon / Gemini Neon 在 Stage 4A 按本文件与各子目录 `README.md` 实施。唯一已落盘的代码契约是 [`harness-shared/src/contracts.ts`](harness-shared/src/contracts.ts)（仅接口签名）。

## 包清单与依赖方向

```mermaid
flowchart TB
  SH["harness-shared（契约 + RPC + lineage + device-identity）"]
  AC["harness-account（MeshAccountProvider 默认实现）"]
  DN["harness-devicenet（host：设备网络 + ControlPlaneAdapter + meshReporter）"]
  GK["harness-gatekeeper（host：v2 三通道 + UDS + 角色 ACL）"]
  HC["harness-headless-control（host：/internal/control/*）"]
  RS["harness-remote-session"]
  RF["harness-remote-files"]
  RW["harness-remote-workspace-ui（client）"]
  DP["harness-devicenet-panel（client，原生 DOM 重写）"]
  AC --> SH
  DN --> SH
  GK --> SH
  HC --> SH
  HC --> AC
  RS --> DN
  RF --> DN
  RW --> SH
  DP --> SH
```

| 包 | 侧 | 单一职责 | 提供服务 / 事件 | 允许依赖 |
|---|---|---|---|---|
| `harness-shared` | host + client | 定义全部中立契约；`ConnectionRpcProtocol`、会话 lineage、`device-identity` | 类型与工具；`whenSignedIn()` | 仅 DSH 原生 API、Node 内置模块 |
| `harness-account` | host + client | `MeshAccountProvider` 默认实现：设备码配对 / 无头注入 / 静态配置 | `ctx.meshAccount`；事件 `mesh/account-changed` | `harness-shared` |
| `harness-devicenet` | host | 设备网络运行时（`devicenet` SDK）、`ControlPlaneAdapter` 默认 HTTP 实现、终端上报 `meshReporter` | `ctx.meshControlPlane`、`ctx.meshDeviceNetwork` | `harness-shared`、`devicenet` |
| `harness-gatekeeper` | host | v2 三通道帧协议、Direct 入口（TCP→**UDS**）、Owner/App-Locked/Guest/**supervisor** 角色 ACL、协议标识 `harness.dsh.v2` 双名协商 | `ctx.harnessGatekeeper` | `harness-shared` |
| `harness-headless-control` | host | `/internal/control/{auth,runtime-state,drain,sessions/:id/bootstrap}`、token 鉴权、runtime-tracker（含 B1 修复）、bootstrap 持久化 | `ctx.harnessSessionContext`；事件 `harness/credentials-injected`、`harness/session-bootstrapped` | `harness-shared`、`harness-account` |
| `harness-remote-session` | host | 跨设备远程会话 | — | `harness-devicenet`、`harness-shared` |
| `harness-remote-files` | host | 跨设备远程文件 | — | `harness-devicenet`、`harness-shared` |
| `harness-remote-workspace-ui` | client | 远程工作区 UI（DSH 原生 slot + 原生 DOM） | slot 注册 | `harness-shared` |
| `harness-devicenet-panel` | client | 设备面板（**重写**：原生 DOM + DSH 设计变量，不带任何 UI 框架） | slot `sidebar.panellist` / `main` | `harness-shared` |

## 红线

1. 零私有依赖：禁止 import 任何企业私有包；禁止出现私有平台名、私有服务名、私有事件名。服务名与事件名只用 `mesh/*`、`harness*` 前缀。
2. 依赖只能指向 `harness-shared` 方向（见上图），禁止循环；client 包不得 import host 包实现。
3. 跨设备协议标识 `harness.dsh.v2` 为首选，必须保留旧标识的握手协商（与已发版客户端互通）。
4. 与 `harness-control` 的线协议只走 `pkg/sdk/meshv1`（`/v1/mesh` 与兼容前缀字节一致）。
5. 打包格式与上游 `dsh-plugin-pack` 一致；云镜像预装同一份插件包。

## Stage 4A 验收

- L0 + L1 社区开箱流程全通：装原版 DSH → 装插件包 → 设备码配对自建 `harness-control` → `byo_server --pair` → 申请云主机 → 设备列表 / P2P / Relay / 远程会话 / 文件 / 工作区 / 休眠唤醒全部可用。
- 每个包：单测覆盖契约行为；`harness-gatekeeper` 保留既有 v2 帧协议与 8MB 断线重放回归用例。
