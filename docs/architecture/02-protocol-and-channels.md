# 02 - 通信与连接协议终态

## 1. 四层协议栈设计（借鉴 VS Code Remote + DeviceNet 混合网络）

1. **L4 智能传输选路层（DeviceNet Transport）**：
   - **连云端节点（个人云主机 / 托管沙箱）**：优先走标准 **`443 WSS` 网关直通通道**（平台 Ingress → Go `harness-control` 粘性网关 → K8s 内网 1 跳进目标 Pod `harness-supervisor`，100% 穿透企业防火墙）；同网段私有化部署可自动优选 LAN TCP 直连；
   - **连 NAT 后个人电脑 / 自备服务器**：优先同网段 LAN TCP 直连（`<5ms`，0 服务端带宽）→ 跨网段 STUN/P2P 打洞 → TURN/WSS Relay 兜底；
   - **模式 C 反向调度本地节点**：复用本地/自备机 `harness-serve` 常驻维持的出站反向隧道。
2. **L5a 可靠会话续传层（Persistent Session & RingBuffer Replay）**：
   - 借鉴 VS Code `PersistentProtocol`：握手签发 `reconnectionToken`（默认保活 3 小时），数据包携带单调递增 `Seq / Ack`，`serve` 端为每条连接维护 **`8 MiB` 内存环形重放缓冲（RingBuffer）**；
   - 笔记本合盖、切 Wi-Fi 或闪断重连后携带 `lastReceivedSeq` 发送 `ReplayReq` 精准补发漏帧，超出窗口则返回 `ResyncRequired` 触发静默快照重同步，实现流式输出与终端零丢字、界面零白屏刷新。
3. **L5b 三通道多路复用与职责分工（定稿核心决策）**：
   - **通道 1 `Control`（最高实时优先级管控流）**：握手认证、心跳 `Ping/Pong`、`ReplayReq/ReplayRes/ResyncRequired`、`activeTurns` 运行态探针、凭据与 `session-config` 热注入、监听端口变更通知、紧急撤权信号；
   - **通道 2 `DSH-Native`（交互高优先级应用流）**：**经由嵌入式 `Gatekeeper` 权限过滤后，同时透传 DSH 原生 `/api/*`（`WS /api/remote.mux`，含上游内置 `@deepseek-ai/dsh-api-terminal-controller` 远程终端 PTY）与 `dsh-better-sidebar` `/sidebar/*`（`WS /sidebar/ws/*`，含远程文件树/读写/上传/Zip 下载/实时监听/23 项 Git 操作）**，原生继承会话流、工作区会话、文件预览、Office 渲染、审批/追问弹窗、Plan/Goal 等全部能力（过渡期通过连接协议号 `v1/v2` 平滑兼容既有客户端桥接；详细 16 字节帧头与流控规格见 [07 - Stage 1 施工级详细设计规格书](07-stage1-v2-protocol-and-agent-convergence-spec.md)）；
   - **通道 3 `Serve-Ext`（后台扩展预留口 —— 不塞入 DSH 插件内部）**：
     - **Stage 1 零重复造轮子**：仅在 `v2` 16 字节固定帧头与优先级调度器（`Chan 1 > Chan 2 > Chan 3`）中预留协议槽位与路由注册口，不重复自研远程终端或工作区文件树；
     - **未建工作区前的轻量选目录保留**：仅保留宿主侧受 `Gatekeeper` 鉴权的轻量 `directoryList / directoryMkdir` 能力，专供客户端创建工作区前的远程文件夹选择弹窗使用；
     - **后续按需扩展挂载**：自动端口映射预览（Port Forwarding，嗅探 `:3000/:5173` 等监听端口映射回本地或侧边栏）以及跨设备超大规模裸流高速分块直传与断点续传。
4. **L6 远端门卫鉴权层（Gatekeeper ACL）**：
   - **Owner 本人票据**：放行工作区、会话、轻量宿主选目录（`directoryList / directoryMkdir`）、原生终端 `terminal/*`、`dsh-better-sidebar` 全套文件读写/上传/Zip/实时监听/Git 与审批/追问；**统一拦截 `/sidebar/api/open.external`**（防止在被控端机器误弹本地浏览器）；
   - **App 锁定票据（自主智能体模式）**：锁死当前会话独立工作区与 `bootstrap(locked=true)` 下发的资源白名单，`403` 拦截 `settings/*`、`credentials/*`、`plugins/*`、`terminal/*`，并做 `$events` 出站事件反向过滤；
   - **Guest 跨用户分享票据**：`403` 硬拦截 `settings/*`、`credentials/*`、`plugins/*`、`terminal/*`、`git.push` 与越界目录，仅放行被授权的 `workspaceId/sessionId`（严格校验 `path/cwd` 实路径不越出授权根目录）与显式分享端口，并做 `$events` 出站事件反向过滤。
