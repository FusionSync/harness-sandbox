# 07 - Stage 1 施工级详细设计规格书：`v2` 三通道协议、嵌入式 Gatekeeper 与自主智能体合流

> 状态：**已评审定稿（2026-12-31）**
> 实施顺序：按 **Batch 1.A（底层 `v2` 帧协议与 Gatekeeper） → Batch 1.B（前端原生多连接路由与双机 VNC 验收） → Batch 1.C（`harness-headless-control` 与上游业务平台自主智能体合流实测）** 分三步稳健落地，每步单测与 `npm run check` 全绿。

---

## 1. 子方案 1.1：`v2` 多虚拟通道分帧、RDP 式优先级流控与断线帧重放

### 1.1 双接入承载方式（在远端同一 `Gatekeeper` 汇合）
- **方式 A（客户端跨设备 / 客户端连云主机）**：基于 **DeviceNet 隧道 + `v2` 二进制多通道分帧**，将 DSH 原生 HTTP + WS 嫁接在交互高优通道上。
- **方式 B（上游业务平台后台自主智能体）**：K8s 集群内网直接走**标准 HTTP + 原生 WebSocket** 直连目标实例 `Gatekeeper`（零 DeviceNet 封装开销；当模式 C 高级用户选择“跑在本地已配对电脑”时，由平台网关在出口透明转入方式 A 隧道，上游平台侧永远只维护一套标准 HTTP+WS 客户端）。

### 1.2 16 字节固定二进制帧头（方式 A 隧道内）

```text
 0                   1                   2                   3
 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|   Chan (1B)   |   Type (1B)   |         StreamId (2B)         |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                           Seq (4B)                            |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                           Ack (4B)                            |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                           Len (4B)                            |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                     Payload (0 .. 65536 B)                    |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
```

- **通道定义（`Chan`）**：
  - `1 = Control`（最高实时优先级）：握手认证、心跳 `Ping/Pong`、`ReplayReq/ReplayAck/ResyncRequired`、`activeTurns` 探针、会话配置同步通知；
  - `2 = DSH-Native`（交互高优先级）：承载 DSH WebServer 全量原生 HTTP 请求流（`/api/*`、`/sidebar/*`）与原生 WebSocket 双向帧流（`/api/remote.mux`、`/sidebar/ws/*`）；
  - `3 = Serve-Ext`（后台扩展预留口）：**Stage 1 仅在协议层预留帧头与路由注册口，不重复自研终端或文件树**（后续按需挂载远程端口本地映射预览或超大规模裸流同步）。
- **帧类型（`Type`）**：`0x01=Open`, `0x02=Data`, `0x03=Close`, `0x04=WindowUpdate`, `0x05=Ack`, `0x06=ReplayReq`, `0x07=ReplayRes`, `0x08=Ping`, `0x09=Pong`。
- **防队头阻塞与流控**：
  - 单帧 `Payload` 切片上限 `64 KiB`；发送调度器按 `Chan 1 > Chan 2 > Chan 3` 严格优先级出队；
  - 每条大流量 `StreamId` 拥有独立接收信用窗口（默认 `512 KiB`），消费后回发 `WindowUpdate(deltaBytes)`。
- **断线零丢字环形缓冲（RingBuffer Replay）**：
  - 仅对可靠重放通道（`Chan 1` 与 `Chan 2` 活跃 WS 流）分配单调递增 `Seq` 并写入远端每连接 **`8 MiB` 环形缓冲**，`reconnectionToken` 默认保活 **3 小时**；
  - 闪断/切网重连发送 `ReplayReq(reconnectionToken, lastReceivedSeq)`：命中窗口则精确重放漏帧；超出窗口则返回 `ResyncRequired` 触发前端静默快照重同步。

---

## 2. 子方案 1.2 & 1.3：嵌入式 `Gatekeeper` 四步流水线与零重造轮子复用

### 2.1 `Gatekeeper` 内部四步流水线（内嵌于 `harness-serve` 宿主侧）
1. **身份归一（Identity Resolver）**：将方式 A（DeviceNet 对端身份）与方式 B（内网服务签名头 / 内部控制令牌）统一解析为 `CallerContext { role: 'owner' | 'app_locked' | 'guest', userId, allowedWorkspaces, allowedSessionIds }`。
2. **入站方法与路径白名单（Inbound ACL）**：
   - 解析 HTTP `/api/<ns>/<method>`、`/sidebar/<route>` 及 WS `/api/remote.mux` 帧内的 `method`：
     - **`Owner`**：放行会话、工作区、文件树、`officeKit`、**原生终端 `terminal/*`**（`dsh-api-terminal-controller`）、**`dsh-better-sidebar` 全套文件读写/上传/Zip/实时监听/Git**、审批/追问 `$events`、Plan/Goal；**统一拦截 `/sidebar/api/open.external`**（防止在被控端机器误弹本地浏览器）；
     - **`App-Locked`（上游平台托管自主智能体）**：放行绑定的 `sessionId` 对话流、审批流与会话工作区文件；`403` 拦截 `settings/*`、`credentials/*`、`plugins/*`、`terminal/*`；
     - **`Guest`（跨用户分享）**：`403` 硬拦截 `settings/*`、`credentials/*`、`plugins/*`、`terminal/*`、`git.push`；仅放行被分享 `workspaceId/sessionId` 且严格校验 `path/cwd` 实路径不越出授权根目录。
   - **未建工作区前的轻量选目录支持**：保留宿主侧受 `Gatekeeper` 鉴权的轻量 `directoryList / directoryMkdir` 能力（解决桌面端 DSH 默认仅挂载互斥 `native` 系统弹窗导致远端无法列目录的问题）。
3. **出站事件反向过滤（Outbound Event Filter）**：过滤 DSH `/api/remote.mux` `$events` 与列表广播，确保 `App-Locked` 与 `Guest` 不会收到未授权会话的事件或标题。
4. **本地免密转发（Local DSH Forwarder）**：自动注入内存截获的本机 DSH `dsh-auth-*` Cookie 与受信任 loopback `Host/Origin` 头，转发至 `127.0.0.1:<dshPort>`。

### 2.2 前端「RemoteApp 原生多连接路由器」（零丢失既有 UI 成果）
- 保留 R6–R10 全部桌面 UI 体验：左侧栏单行 `[远程文件夹图标] 工作区名 [设备名]`、本地 `Ungrouped` 严格位于 `Remote` 上方、本地/远程同路径严格隔离、顶部 `[+]` 与新对话页 `WorkspacePicker` 添加远程工作区弹窗。
- 将底层数据面切换为基于 `v2` 通道 2 的原生 DSH 连接池（`peerConns.get(envId)`）：
  - 按 `ac~<envId>~<sessionId>` / `aw~<envId>~<workspaceId>` 统一剥离/回贴前缀，透明路由 `/api/*`、`WS /api/remote.mux`、`/sidebar/*`、`/sidebar/ws/*`；
  - 移除 `installRemoteTerminalGuard`（解锁真远程 PTY 终端）与受限手写 `sidebar-bridge.ts`（解锁远端文件编辑、上传、Zip 下载、`fs-watch` 与远程 Git 面板），同时原生打通远程审批弹窗与追问卡片；
  - 保留握手期协议协商（若对端为尚未升级 `v2` 的旧版客户端，可优雅回退或提示升级）。

---

## 3. 子方案 1.4：`harness-headless-control` 控制阀门与自主智能体合流

新增纯 `host` 插件 `harness-headless-control`（仅受内部控制令牌 / `Gatekeeper` 管理权限调用，Agent Shell 不可见）：

1. **`POST /internal/control/auth`**：无头热注入与续期 `{ controlPlaneUrl, accessToken, tenantId, principal }`，驱动 `harness-account`（`MeshAccountProvider`）及外部叠加包桥接层激活无头登录态与云模型自动同步。
2. **`POST /internal/control/sessions/:sessionId/bootstrap`**（企业私有叠加包可按需挂载上游业务平台的兼容路径别名）：
   - 持久化写入 `harness_session_config` JSON 存储域（解决老后端纯内存 Map 回收即丢问题），触发 `harness/session-bootstrapped`；
   - 支持 `mode: "cloud_host" | "autonomous_agent"` 与 `locked: true`（锁死智能体专属 `systemPrompt`、`extraBody`、授权资源白名单，并强制拒绝 `danger-full-access` 提权）；
   - 支持会话工作区文件树/上传/下载内部接口兼容，确保上游业务平台切换零业务侵入。
3. **关键顽疾根治与能力对齐**：
   - **原生 Subagent 上下文自动继承**：平台工具与提示词组装按 `sessionId -> session.header.parentSession` 链向上查找会话配置，彻底根治 DSH 原生 `subagent` / `subagent_fork` 报 `not bootstrapped` 的断链缺陷；
   - **MCP 扩展补齐 `SSE` 传输**：除 `HTTP`（Streamable HTTP）外支持 `SSE` 传输挂载；
   - **外部叠加包上下文透传与输出契约**：通过不透明 `pluginContext` 与事件钩子向企业私有叠加包开放知识库引用溯源与文件交付标签等平台 Web 前端渲染契约。
4. **`GET /internal/control/runtime-state` & `POST /internal/control/drain`**：输出精确 `{ activeTurns, activeSessions, activeTerminals, lastActiveAt }`，为 Stage 2 Go `harness-supervisor` 零误杀休眠提供标准南向探针。
