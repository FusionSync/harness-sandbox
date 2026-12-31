# 01 - 终态统一节点模型、三种启动方案与开源三层解耦

## 1. 终态统一节点模型（模式 C）

全平台统一抽象为 **「薄 UI 取景器（桌面客户端 / Web / 移动端） + 同构无头计算节点（`harness-serve`）」**，覆盖 4 类对等环境（`<envId>::<resource>`）：
1. **本机内置节点（Local Serve）**：桌面端内置守护进程，离线可用；
2. **跨设备个人电脑（Peer Serve）**：开启允许远程访问的个人 Mac / Win / Linux；
3. **自备服务器节点（Standalone BYO Serve）**：用户自有 AutoDL 显卡机 / Linux 开发机一行命令配对常驻；
4. **云端弹性沙箱（Cloud Sandbox Serve）**：由 `harness-sandbox` 统一编排调度的云端实例。

**个人云主机与平台 Web 自主智能体的关系（定稿：模式 C）**：
- **同镜像默认分池保稳定**：底层 100% 共用同一个 `harness-serve` 无头内核与 `host` 插件集，但默认运行在逻辑隔离的**「个人云主机池（自由模式）」**与**「平台自主智能体托管池（策略锁定模式）」**，用户折腾坏个人云主机绝不影响标准自主智能体服务可用性；
- **个人云盘实时互通**：两池按授权自动挂载同一用户的 `/home/sandbox/clouddrive` 共享文件目录；
- **高级自选执行节点**：因四端内核完全同构，支持高级用户在 Web 发起自主智能体任务时将目标执行环境切换至「我的个人云主机」或「我已配对的本地电脑/显卡机」（复用该节点常驻出站隧道）。
- **一人多机扩展**：数据结构原生按 `(tenant_id, user_id, env_id)` 建模，天然支持单用户拥有多台不同规格的云主机。

---

## 2. 同一个 `harness-serve` 无头内核 + 三种启动外壳

- **唯一共用内核 `harness-serve`**：纯 Node (`>=22.18`) 进程 = `serve` 宿主守护层（门卫 Gatekeeper、宿主级目录/大文件/端口转发/PTY 扩展通道、排他锁、探针） + 无头 DSH + `kind: "host"` 插件集（**零 Electron、零前端 UI 代码**）。
- **方案一：桌面客户端带 UI 启动（Desktop GUI Launch）**：Electron 桌面壳（Desktop Shell）以 `ELECTRON_RUN_AS_NODE=1` 拉起本地 `harness-serve`，渲染进程加载 `kind: "ui"` 插件；UI 登录后推送凭据，直读本机磁盘。
- **方案二：单机无头 CLI 直启（Standalone Serve Launch）**：`harness-serve` CLI 独立守护运行（`--pair` 配对入网或一次性引导票据注入），同时支撑用户自备 Linux 服务器接入与 K8s `1 Pod = 1 实例` 强隔离独享容器。
- **方案三：云端单容器多实例池化启动（Pooled Supervisor Launch）**：容器 PID-1 为 **Go `harness-supervisor`**，通过非特权 `bwrap + UserNS + Cgroup v2 + 私有 Unix Socket` 按需拉起/休眠多个 `harness-serve` 子进程，通过私有控制口热注入短期凭据与锁定策略。

---

## 3. 可独立开源的三层彻底解耦边界

1. **上游业务平台层（Upstream Business Platform + 桌面端 UI）**：负责账号、RBAC、计费配额、智能体业务配置；仅通过标准中立 OpenAPI + WebSocket 调用控制层中间件。
2. **通用沙箱编排层（可独立开源：`harness-sandbox` 仓 = Go `harness-control` + Go `harness-supervisor`）**：**零上游私有平台概念**，开箱即可编排官方纯净 DSH；提供不透明 `pluginContext` JSON 透传槽与 `sharedMounts` 声明式挂载契约。
3. **插件扩展叠加包（开源 `harness-mesh` L1 + 企业私有叠加包 Enterprise Overlay L2）**：以只读 Overlay Bundle 挂载进沙箱镜像，分别提供标准 DeviceNet 入网/无头控制能力与按需扩展的云模型、知识库/MCP/Skill 业务能力。
