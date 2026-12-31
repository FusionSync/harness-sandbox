# 05 - K8s 双轨弹性扩缩容、双态分离状态机与点击即唤醒

## 1. K8s 双轨弹性扩缩容（统一 `RuntimeBackend` 接口）

Go `harness-control` 通过统一 `RuntimeBackend` 接口同时管理两类运行时池：

### 轨道 A：高密度共享池（`SharedPoolBackend` —— 主力默认，1 Pod = 16~24 `bwrap` 槽位）
- **基于「热槽水位」的 KEDA 预扩容**：导出 Prometheus 指标 `harness_pool_free_slots` 与 `harness_pool_pending_requests`；当剩余空槽 `< WARM_FREE_SLOTS`（如 6 个）或利用率 `> 70%` 时，KEDA 提前预扩新 Pod，确保用户唤醒永远命中现成热槽（**`< 1.5s` 拉起**）。
- **零误杀优雅缩容三道护栏**：
  1. **Bin-Packing 装箱调度**：新唤醒实例优先调度至已用较多但未满（`< 80%`）的健康 Pod，让尾部低负载 Pod 自然排空；
  2. **K8s `pod-deletion-cost` 防误删权重**：Go `client-go` 实时更新各 Pod 注解 `deletion-cost = active_slots*100 + active_turns*1000`，空载 Pod 权重为 0，K8s 缩容 100% 优先回收空载 Pod；
  3. **滚动升级 `Draining` 排空**：旧 Pod 先置 `Draining` 拒接新用户，空闲槽位静默刷盘漂移，活跃 Turn 跑完当前轮再优雅退出。

### 轨道 B：强隔离独享池（`AgentSandboxBackend` —— 高敏/VIP/重算力档，1 Pod = 1 实例）
- 原生对接 `kubernetes-sigs/agent-sandbox` CRD（`SandboxTemplate` + `SandboxWarmPool` + `SandboxClaim`），可配 `runtimeClassName: gvisor | kata`；
- 强制 `automountServiceAccountToken: false`、禁用动态 env/PVC 注入保 100% 命中热池、配置 DNS `ndots: "2"` + `single-request-reopen`；空闲时置 `operatingMode: Suspended` 保 PVC 释算力。

---

## 2. 双态分离状态机（PG Intent vs Redis/实探 Observed）

- **PostgreSQL 期望态（Intent）**：`Active（允许按需唤醒）` / `Stopped（用户主动关机）` / `Revoked（管理员封禁）` + 池档位与配额。
- **Redis + Go Supervisor 15s 真实探活运行态（Observed）**：
  - `Stopped / Suspended（0 算力保盘）` → 收到流量/点击自动进入 `Waking（~1.5s 抢双锁+挂载+注入凭据+UnixSocket 探活 200）` → `Ready（在线空闲）` ⇄ `Busy（存在活跃 Turn 或活跃远程流，硬锁禁止空闲休眠）`；
  - `Ready` 空闲满阈值（默认 30min）且主动查询实例确认 **`activeTurns == 0`** → `Draining（刷盘 + DeviceNet 优雅下线 + 释锁）` → `Suspended`；
  - 任意状态收到 `Revoke` → Go Supervisor **`< 2s` 强断全部 WS/隧道 + 杀进程组 + 释放双锁** → `Stopped`。

---

## 3. 客户端「休眠态保留 + 点击即唤醒（Click-to-Wake）」

- 个人云主机进入 `Suspended` 后算力归零，但客户端 `Devices` 页与左侧边栏 `Remote` 区保留其缓存工作区条目（带轻量待机微标）；
- 用户在侧边栏直接点击该云主机工作区、打开文件或发送消息时，请求经 Go `harness-control` 自动透明触发 `Suspended -> Waking -> Ready`（`~1.5s` 就绪）并续连执行，无需先去设备页手动开机。
