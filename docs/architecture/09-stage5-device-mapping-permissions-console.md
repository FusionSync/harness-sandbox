# 09 — Stage 5 规格书：双锚点设备映射、4 档渐进式权限引擎与内嵌开源控制台

> 版本：v1.0（Stage 5 Implementation Spec）　日期：2026-12-31
> 承接基线：[08 - Stage 2 楼管与全家桶开源中间件定稿规格书](08-stage2-supervisor-and-fullstack-oss-spec.md) 与 [ARCHITECTURE_DIRECTORY.md](../../ARCHITECTURE_DIRECTORY.md)

---

## 1. 一体化产品定位与分层边界

开源互联与云沙箱生态由两个严格解耦、可独立部署亦能无缝协同的仓库组成：

| 仓库 | 语言 / 运行时 | 核心职责 | 边界红线 |
|---|---|---|---|
| **`devicenet`**（独立仓） | Node.js / TypeScript | 通用设备互联与多路传输 SDK：端到端加密通道、P2P/TURN/Circuit-Relay-v2 选路、协议无关字节流与多路复用 | 不绑定任何业务控制台、沙箱或编排系统 |
| **`harness-sandbox`**（本仓） | Go 1.23（零第三方依赖）+ TypeScript（L1 插件套件） | 统一控制面（`harness-control`：设备注册表 / 信令 / ICE+Relay / 权限引擎 / 调度 / 唤醒 / 扩缩容 / `/console`）+ 多实例弹性沙箱楼管（`harness-supervisor` + `harness-inner-bwrap`）+ K8s/KEDA Helm Chart + L1 开源 DSH 插件套件（`packages/harness-mesh/*`） | 100% 开源中立，零私有业务词、零私有平台耦合；Go 核心仅用标准库 |

二者协同形成完整链路：客户业务系统保持自有用户体系与设备台账，只需通过标准的 `/v1/*` 控制面 API 与 `devicenet` 协议即可获得**四类统一节点（`desktop` / `byo_server` / `cloud_sandbox` / `agent_sandbox`）的互联、渐进式权限治理、点击唤醒与弹性多槽隔离**。

---

## 2. 双表正交 + 双锚点设备映射模型

### 2.1 双表正交原则

客户业务系统的「资产/设备台账」与 `harness-control` 的「实时互联控制面」严格正交解耦：

- **业务台账侧（客户系统拥有）**：负责资产归属、组织架构、计费、标签、审批与业务元数据，以业务主键 `external_id`（`ids.ExternalID`）标识设备。
- **控制面侧（`harness-control` 拥有）**：以 `MeshNode` 为唯一运行时真相，维护密码学身份、实时在线态（`online` / `offline` / `suspended` / `waking`）、代际（`boot_id`）、网络端点（`endpoints`）、能力标签（`capabilities`）与封禁态（`banned`）。

### 2.2 双锚点映射与防伪造顶号

每个 `MeshNode` 同时具备两个不可混淆的锚点：

1. **业务映射锚点 `external_id`（可选但全局租户内唯一）**：
   - `ids.ExternalID` 遵循安全标识符校验规则（字母数字开头，仅允许 `[A-Za-z0-9_.-:]`，禁止 `..`，最大 128 字符）。
   - 支持客户后端通过 `POST /v1/nodes/batch-status`、`GET/DELETE /v1/nodes/by-external/{externalId}`、`POST /v1/nodes/by-external/{externalId}/ban|unban` 直接按自有业务 ID 批量查询或治理设备，无需在业务库同步内部 `nodeId`。
   - 沙箱意图（`SandboxIntent`）与 `MeshNode` 通过显式 `ExternalID` / `SandboxRef`（`{sandboxId, pool, intent}`）关联，彻底解除 `NodeID == SandboxID` 的硬编码耦合。

2. **密码学身份锚点 `device_net_id == derive(public_key)`（强制校验）**：
   - 派生规则与端侧 `packages/harness-mesh/harness-shared/src/device-identity.ts` 保持 100% 字节一致：
     ```text
     rawPub       = 32-byte Ed25519 public key (or canonical PKIX DER for ECDSA)
     device_net_id = "dn_" + hex(sha256(rawPub))[:32]
     ```
   - `mesh.Registry.Register` 在验证一次性 challenge 签名后，强制校验提交的 `device_net_id` 必须严格等于 `DeriveDeviceNetID(public_key)`（为空时由服务端自动派生）；任何不匹配或跨节点顶号（已被另一 `NodeKey` 占用的 `device_net_id`）均立即拒绝（`ErrDeviceNetIDMismatch` / `ErrScopeViolation`）。
   - 核心 `mesh` 逻辑严禁按 `hostname` 自动合并设备；遗留的 `/terminal/report/register` 按 `hostname` 兼容逻辑下沉隔离至 `internal/control/mesh/legacy_report.go` 的 `LegacyReporter` 兼容路径。

### 2.3 能力标签与封禁隔离

- **能力标签 `capabilities []string`**：规范化去重保存设备支持的应用协议能力（如 `dsh.v2`、`tcp`、`custom.*`），参与权限策略中的协议能力过滤与拓扑可视化展示。
- **`banned` 与 `allowRemoteAccess` 严格二分**：
  - `AllowRemoteAccess`：设备持有者自控的「是否允许他人远程接入」开关；
  - `Banned`：管理员/服务侧的强制安全封禁标记。节点被 `ban` 后立即踢断活跃信令 WS 与代理连接，并同步拒绝后续 `challenge` / `register` / `heartbeat` / `ready` / `signal`。
- **全生命周期清理**：
  - `DELETE /v1/nodes/{nodeId}` 及 `by-external` 变体级联执行：踢断信令 WS（close 1008）→ 关闭关联沙箱代理流 → 吊销该节点全部关联授权（`Grant`）→ 删除 `MeshNode`。
  - `Scheduler.Revoke` 同步清理关联授权，将节点意图置为 `IntentRevoked` 与 `PresenceOffline`；`mesh.List` 默认过滤 `IntentRevoked` 节点，不留活跃僵尸节点。

---

## 3. 4 档渐进式权限接入梯子与统一策略引擎

客户可按自身研发投入与安全合规等级平滑演进，四档共用同一套 `Authorizer` 引擎与 **Deny-Overrides 铁律**：

```text
优先级铁律（Deny-Overrides）：
  Revocation / Banned / Explicit Deny  >  L2 Push  >  L1 JWT  >  L0 Local
  （启用 L3 Policy Webhook 时，Webhook 拒绝同样不可被低优先级放行覆盖）
```

| 档位 | 适用场景 | 接入成本 | 原理与延迟 |
|---|---|---|---|
| **L0 Local（本地内建）** | 开源自托管、个人/小团队、`builtin` 鉴权 | 零代码 | 直接使用控制面 `/v1/grants` 或 `/console` 创建个人/群组/标签授权 |
| **L1 零回调 JWT** | SaaS 快速集成（90% 企业首选） | ~10 行签发代码 | 客户后端签发短 TTL JWT（JWKS/OIDC/Builtin），携带 `groups`、`display_meta`、`peer_grants` 声明；`harness-control` 本地验签授权，**零回调客户后端** |
| **L2 事件推送 + 秒撤** | 多租户协同、组织变更频繁、需 `<2s` 强撤权 | 推送 + 撤权 API | 客户后端以 `externalRef` + 单调 `revision` 幂等 Upsert/Delete `PolicyBinding`；离职/封号时调 `POST /v1/principals/{userId}/revoke`（单调 `revoked_before` + `jti` 黑名单 + 实时踢断 WS/代理），`<2s` 压倒未过期 JWT |
| **L3 政企可选实时 Policy Webhook** | 金融/政企动态审批、工单/风控实时判定 | 实现 1 个 HTTP 回调 | `<=1.5s` 超时 + singleflight 并发合并 + `HMAC-SHA256(ts + "." + body)` 验签 + 防 SSRF（禁重定向、默认拒绝私网/回环/云元数据 IP）；故障时**仅对已验证的本人连自己非高危操作提供 60s SWR 宽限，跨人分享/新设备/高危操作一律 Fail-Closed** |

### 3.1 4 套一键权限预设与 7 项原子能力

7 项原子能力：

`connect`、`session.read`、`session.write`、`files.read`、`files.write`、`terminal.exec`、`settings.admin`

4 套一键预设（`Preset`）：

| Preset | 映射 Gatekeeper Role | 能力上限（单调不可放大） | 默认 `allowTerminal` | 典型用途 |
|---|---|---|---|---|
| `viewer` | `guest` | `connect`, `session.read`, `files.read` | `false` | 只读旁观 / 协助排查 / 审计只读 |
| `collaborator` | `guest` | `connect`, `session.read`, `session.write`, `files.read`, `files.write` | `false` | 结对协作（默认禁开终端，防越权提权） |
| `agent_locked` | `app_locked` | `connect`, `session.read`, `session.write`, `files.read`, `files.write` | `false` | 托管自主智能体（严格锁定会话/路径，禁终端与设置） |
| `owner` | `owner` | 全部 7 项能力 | `true` | 设备持有者或显式全权委托 |

**安全铁律**：
- 非 `owner` 授权默认 `allowTerminal=false`；
- 预设设定能力上界：同时指定 `preset` 与 `capabilities` 时取交集（**单调收敛、绝不放大**）；
- 角色票据 `TicketClaims` 完整携带 `GrantID`、`DecisionID`、`AllowTerminal`、`Capabilities`、`Preset`；
- 未授权的 `admin`/`service` **严格 Fail-Closed**（返回 `403 Forbidden`），废止旧版静默降级为 `RoleAppLocked` 的兜底逻辑；仅显式匹配策略绑定或开启服务级开关 `AllowImplicitServiceAccess` 时放行。
- JWKS/OIDC/Introspect 模式下取消空租户声明静默兜底 `"default"`，必须由上游携带租户声明或通过 `HARNESS_CONTROL_AUTH_DEFAULT_TENANT` 显式配置。

### 3.2 统一 `PolicyBinding` 模型与 R4 边界

为严守 [ARCHITECTURE_DIRECTORY.md](../../ARCHITECTURE_DIRECTORY.md) **R4 依赖红线**（`internal/control/grant` 严禁 import `internal/control/mesh`），资源抽象 `ResourceDesc`（含 `NodeKey`、`ExternalID`、`Kind`、`Labels`、`Capabilities`、`Banned`）定义于 `internal/control/grant`，由 L5 `api` 与装配层完成 `mesh.Node → grant.ResourceDesc` 映射。

`PolicyBinding`（平滑扩展自 `Grant`）支持：
- **主体引用 `SubjectRef`**：`{tenantId, type: user | group | role | tenant | service, id}`；
- **资源选择器 `ResourceSelector`**：精确 `nodeKey`、`externalId` 或 `labels` 标签选择器（全量 KV 匹配）；
- **效果与来源**：`effect: allow | deny`、`source: local | jwt | push`、`externalRef`、`revision`（按 `externalRef` 幂等 Upsert/Delete 并校验单调版本）。

### 3.3 实时权限模拟器

`POST /v1/policy/simulate` 接受 `{principal, nodeId/externalId/resource, capability, protocol, sessionId}`，执行与生产完全一致的 `ChainAuthorizer` 判定链路，返回 `{allowed, outcome, decisionId, preset, role, capabilities, protocols, allowTerminal, matchedRule, source, reason}`，支撑管理员秒级排障与灰度审计。

---

## 4. 内嵌 `/console` 开源控制台架构

- **成熟前端栈 + 单二进制嵌入**：前端源码位于 `web/console/`，采用 **React 18 + TypeScript + Vite + Tailwind CSS + Radix UI（shadcn/ui 风格封装组件）+ `lucide-react` + `@antv/x6`** 现代开发者控制台体系与交互式拓扑画布（支持暗色/亮色主题切换，零手搓底层交互原语，零外部 CDN 外链）；构建产物输出至 `internal/control/console/dist/`，由 Go `//go:embed all:dist` 直接编译进 `harness-control` 单二进制并挂载于 `/console`（配置项 `HARNESS_CONTROL_CONSOLE_ENABLED`，默认 `true`），`go.mod` 保持 100% 纯 Go 1.23 标准库零第三方依赖。
- **零鉴权绕过原则**：`/console` 仅提供静态前端资源，不持有任何内建特权后端路由；操作员在顶栏输入 API Key 或 JWT 后，所有读写均通过标准 Bearer 鉴权调用公开 `/v1/*` API。
- **5 页结构**：
  1. **Overview（总览）**：节点总数与 4 类分布、在线数、沙箱运行态、Supervisor 容量与权限模式摘要；
  2. **Topology（互联拓扑）**：消费 `GET /v1/topology` 的交互式 SVG 拓扑画布，展示四类节点、能力标签、在线/休眠/封禁态与实时信令活跃边；
  3. **Nodes & Sandboxes（节点与沙箱）**：按类型/状态/标签/`externalId` 筛选，一键唤醒/休眠/停止/吊销/封禁/解封/删除与批量状态查询；
  4. **Permissions & Simulator（权限授权与模拟器）**：基于 4 套预设创建/撤销个人、群组、标签授权，一键秒撤用户（`<2s` Kill Switch），以及实时「权限模拟器」；
  5. **Pairing & Quickstart（配对与接入向导）**：生成一次性 `--pair` 配对码，提供可直接复制的 L0 / L1（10 行零回调 JWT）/ L2（事件推送 + 秒撤）/ L3（Policy Webhook）多语言接入代码模板。
