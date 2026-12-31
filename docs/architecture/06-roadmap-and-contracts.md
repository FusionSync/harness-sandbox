# 06 - 三仓永久接口契约总表与四阶段零返工演进路线图（已按「先合后立」优化定稿）

## 1. 三仓永久职责边界与接口契约

| 仓库 | 定位与开源属性 | 核心产出 | 标准边界契约 |
| --- | --- | --- | --- |
| **`harness-sandbox`** | **100% 业务中立，未来可直接独立开源** | Go `harness-control`（集群控制中间件与粘性网关）<br>Go `harness-supervisor`（容器 PID-1 多实例隔离管家）<br>Docker & Helm 编排 | **北向（对上游业务平台 / 任意宿主平台）**：标准 OpenAPI `/v1/sandboxes/{ensure,suspend,stop,revoke,status}` + 粘性隧道 `/v1/tunnel/{sandboxId}/*` + `/metrics`。<br>**南向（对沙箱内核）**：私有 Unix Socket `/run/harness/slot-k/serve.sock` + 标准控制口（透传不透明 `pluginContext`、查询 `activeTurns`、触发 `drain`）。**零上游私有平台代码！** |
| **`harness-mesh` + `devicenet` + 桌面客户端壳** | **开源插件套件、传输内核与客户端壳层** | 桌面客户端（方案一）<br>`harness-serve` 独立无头产物包（方案二 CLI & 方案三容器 Overlay，`manifest.json` + SHA-256） | 插件显式标记 `kind: "ui" \| "host"`。<br>`harness-serve` 宿主守护层承载 Gatekeeper、`v2` 三通道协议、任意目录/大文件/端口映射/PTY 扩展通道；DSH `host` 插件层承载 `harness-headless-control`（无头登录热注入、自由/锁定双模式、原生子智能体上下文继承）及通过 Enterprise Overlay 扩展的云模型/MCP/Skill/Agent/KB 插件。 |
| **上游业务平台（Upstream Business Platform + 集群部署仓）** | **平台业务控制与集群基础设施层** | 云主机与自主智能体业务 API<br>K8s `nfs-storage` / CephFS / KEDA / Ingress | 负责账号鉴权、RBAC 资源白名单、配额计费、模式 C 执行节点选择；仅调 `harness-control`（及过渡期直连 `harness-serve`）标准接口下发意图与白名单，彻底解耦容器与长连接运维。 |

---

## 2. 零返工四阶段实施路线图（按「先立合 → 再立根 → 再上云 → 拓生态」定稿）

> **排序核心逻辑**：先把通信协议（`v2` 三通道 + 原生 DSH WS 透传 + Gatekeeper + 宿主扩展通道）与自主智能体控制阀门（`headless-control`）彻底统一合流并验证成熟，随后 Go `harness-supervisor` 与 Go `harness-control` 直接托起终态 `harness-serve (v2)` 内核，**全程零过渡包袱、零二次协议返工**！

### Stage 1（原 Phase 3 提前）：立住「合」—— `v2` 三通道协议升级（原生 WS 透传 + 断线重放 + 工作站扩展）与自主智能体后端合流
1. **`v2` 三通道多路复用与断线帧重放**：
   - 通道 1 `Control`：心跳探活、`activeTurns` 探针、凭据与会话策略热注入、端口变更通知、紧急撤权；
   - 通道 2 `DSH-Native`：透传 DSH 原生 `HTTP /api/*` + `WS /api/remote.mux`，前挡 `Gatekeeper` 三档票据权限过滤（Owner / App 锁定 / Guest 分享），配帧序号环形缓冲（RingBuffer Replay）实现断网/切 Wi-Fi 零丢字重连；前端升级为多端原生连接路由器，100% 保留单行远程侧边栏与同路径隔离体验；
   - 通道 3 `Serve-Ext`（`harness-serve` 宿主扩展通道，独立流控不堵对话）：任意目录浏览/建目录、跨设备 GB 级大文件分块直传、真远程 `node-pty` 终端、沙箱监听端口自动嗅探与本地映射预览。
2. **自主智能体合流（`harness-headless-control` + 上游业务平台对接）**：
   - 落地 `harness-headless-control`（无头凭据热注入、自由/锁定双模式、沿 `parentSession` 自动向原生 Subagent 继承上下文，并通过不透明 `pluginContext` 承接企业私有叠加包扩展）；
   - 打通上游业务平台自主智能体后端对接新 `harness-serve` 标准契约，具备替代旧版单体无头运行时的完整功能。

### Stage 2（原 Phase 1）：立住「根」—— 标准无头产物 `harness-serve` + Go `harness-supervisor` 单容器多实例底座
1. 客户端仓按 `kind: "ui" | "host"` 拆出剔除 30+ UI 插件的 `harness-serve` 固定无头产物包，并支持方案二 CLI 单机无头直启（`--pair` 自备服务器入网）。
2. `harness-sandbox` 实现 Go 容器 PID-1 `harness-supervisor`（非特权 `bwrap` + UserNS 零 `chown` + 私有 Unix Socket 防环回扫描 + 单槽 Cgroup/Rlimit + 内存截获 Launch Token + `.harness-lock.json` 目录锁 + 活跃 Turn 感知的空闲休眠），开箱兼容官方纯净 DSH 与内部 `harness-serve (v2)`。

### Stage 3（原 Phase 2）：立住「云」—— Go `harness-control` 控制中间件 + K8s 弹性共享池 + 云盘漂移 + 点击即唤醒
1. `harness-sandbox` 实现无状态 Go `harness-control`（PG Intent / Redis Observed 双态分离、Redis 单写者租约 + Fencing 自杀防脑裂、Bin-Packing 装箱调度、443 WSS / 内网粘性网关、KEDA 热槽预扩指标 + `pod-deletion-cost` 零误杀缩容）及 Helm Chart（挂载 `nfs-storage` RWX，0 SQLite 进 NFS）。
2. 全面上线个人云主机池 + 自主智能体托管池（模式 C 分池 + `/clouddrive` 个人云盘实时互通 + 高级用户自选执行节点）与客户端侧边栏**「休眠态保留 + 点击 1.5s 透明唤醒（Click-to-Wake）」**，正式下线旧版单体无头运行时。

### Stage 4：立住「生态」—— 高敏微虚机独享档 + CephFS 硬配额 + 连接器/记忆 + 独立开源就绪
1. `harness-control` 扩展 `AgentSandboxBackend`（对接 `kubernetes-sigs/agent-sandbox` WarmPool + `gVisor/Kata` 独享 VIP 档）及 Rook CephFS 原生目录内核硬配额；
2. 按需合入**双栖默认常驻连接器**、**极简云同步跨设备记忆**与 **7×24 云端唤醒定时任务**，具备 `harness-sandbox` 独立开源发布条件。
