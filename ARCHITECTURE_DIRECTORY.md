# ARCHITECTURE_DIRECTORY.md — 全家桶权威施工地图

> 版本：v1（Architecture Frozen）　日期：2026-12-31　架构设计：Claude Opus 5.5
> 规格依据：[docs/architecture/08-stage2-supervisor-and-fullstack-oss-spec.md](docs/architecture/08-stage2-supervisor-and-fullstack-oss-spec.md)（下称「08 规格」）

> [!IMPORTANT]
> **研发分工铁律**：本文件与仓库中所有 `doc.go` / `types.go` / `client.go` / `contracts.ts` / schema / values 契约由 Claude Opus 5.5 定稿。**此后一切具体开发、测试、调试统一交由 Gemini Carbon / Gemini Neon 执行**，按本地图「按图索骥」在既有包内补齐实现文件。实现过程中如需**修改契约签名、新增包、改变依赖方向或引入第三方依赖**，必须先提交架构变更（见 §7），不得自行改动。

---

## 0. 仓库定位

`harness-sandbox` 是一个 **100% 中立、可独立开源** 的全家桶中间件仓库：

1. **DeviceNet 设备互联控制面与中继**：`harness-control` 内的 Mesh 节点注册 / 信令 / ICE·TURN / Relay；
2. **多实例 Sandbox 楼管**：每 Pod 一个 `harness-supervisor`（PID 1），单容器内多槽 bwrap 隔离运行官方 DSH；
3. **K8s 自动弹性扩缩容**：`harness-control` 调度 + 双锁漂移 + KEDA 水位 + 信令拦截 1.5s 唤醒；
4. **四层乐高开源 DSH 插件套件**：`packages/harness-mesh/*`（L1），叠加在原版 DSH（L0）之上，企业私有叠加包（L2）只能在外部扩展。

仓库内**禁止出现任何私有业务平台名、私有插件名或私有仓库路径**（CI 以关键字扫描兜底，见 §6）。

---

## 1. 全仓目录树总览

图例：`[契约]` 已落盘的接口/类型骨架；`[预留]` 仅 README 说明，由开发模型创建；`→` 后为批次。

```text
harness-sandbox/
├── README.md                              项目定位与文档导航
├── ARCHITECTURE_DIRECTORY.md              本施工地图
├── go.mod                                 Go 1.23，仅标准库
├── .gitignore
│
├── cmd/                                   可执行入口（只做装配，不含业务逻辑）
│   ├── harness-supervisor/main.go         [契约] 每 Pod PID 1 楼管                      → 2B
│   ├── harness-control/main.go            [契约] 无状态统一控制中心                     → 3A~3C
│   └── harness-inner-bwrap/main.go        [契约] 内层沙箱遮蔽包装器（runnerCommand）    → 2A
│
├── pkg/sdk/                               对外唯一可 import 的北向契约（DTO + Client 接口）
│   ├── doc.go  README.md
│   ├── supervisorv1/{doc,types,client}.go [契约] Supervisor /v1/sandboxes, /v1/capacity  → 2B
│   ├── controlv1/{doc,types,client}.go    [契约] Control /v1/intents, /v1/nodes, webhook → 3B
│   └── meshv1/{doc,types}.go              [契约] 设备网格线协议（snake_case，双前缀）    → 3A
│
├── internal/
│   ├── pkg/                               共享叶子包（只依赖标准库）
│   │   ├── doc.go
│   │   ├── secret/secret.go               [契约] Secret 脱敏值类型、Generator、Revealer
│   │   ├── lifecycle/lifecycle.go         [契约] Component / Health / Group
│   │   ├── clock/clock.go                 [契约] 可注入时钟
│   │   ├── ids/ids.go                     [契约] SandboxID / NodeID / NodeKey 等强类型 ID
│   │   └── metrics/metrics.go             [契约] 零依赖指标注册表端口
│   │
│   ├── innerbwrap/{doc,types}.go          [契约] 内层 argv 改写纯函数（遮蔽清单）       → 2A
│   │
│   ├── supervisor/                        harness-supervisor 内部（Stage 2B）
│   │   ├── doc.go                         分层与红线
│   │   ├── config/{doc,types}.go          [契约] L1 配置与环境变量面
│   │   ├── logredact/{doc,rules}.go       [契约] L1 槽日志脱敏规则
│   │   ├── metrics/{doc,names}.go         [契约] L1 冻结指标名与权重
│   │   ├── storage/{doc,types}.go         [契约] L2 挂载解析 + .harness-lock.json 存储锁
│   │   ├── probe/{doc,types}.go           [契约] L2 能力探测 → isolationLevel / 资源档
│   │   ├── sandbox/{doc,types}.go         [契约] L2 外层 bwrap argv 构建器 + pasta netns
│   │   ├── procs/{doc,types}.go           [契约] L2 进程树 spawn / 收割 / 终止
│   │   ├── resources/{doc,types}.go       [契约] L2 cgroup 委派 / 用户态看门狗
│   │   ├── slot/{doc,types}.go            [契约] L3 槽位状态机 + fd3 + 空闲判定 + Manager
│   │   ├── proxy/{doc,types}.go           [契约] L4 HTTP/WS 反代 → 槽 Gatekeeper UDS
│   │   └── api/{doc,types}.go             [契约] L4 北向 HTTP 服务
│   │
│   └── control/                           harness-control 内部（Stage 3）
│       ├── doc.go                         分层与红线
│       ├── config/{doc,config}.go         [契约] L1 配置
│       ├── auth/{doc,types}.go            [契约] L1 AuthProvider（builtin|oidc|jwt-jwks|introspect）
│       ├── lease/{doc,types}.go           [契约] L1 单写者租约 + fencing epoch + 命名锁
│       ├── mesh/{doc,types}.go            [契约] L2 MeshNode 注册表 / 在线租约
│       ├── ice/{doc,types}.go             [契约] L2 TURN REST 凭据 + Relay 下发
│       ├── grant/{doc,types}.go           [契约] L2 跨用户分享 + 角色票据
│       ├── signal/{doc,types}.go          [契约] L3 信令中心 + Interceptor 扩展点
│       ├── scheduler/{doc,types}.go       [契约] L3 意图调和 / Bin-Packing / RuntimeBackend
│       ├── autoscale/{doc,types}.go       [契约] L3 KEDA 水位 + pod-deletion-cost
│       ├── webhook/{doc,types}.go         [契约] L3 签名出站事件
│       ├── wake/{doc,types}.go            [契约] L4 Click-to-Wake（实现 signal.Interceptor）
│       ├── api/{doc,types}.go             [契约] L5 北向 /v1 + /v1/mesh 路由
│       ├── compat/{doc,types}.go          [契约] L5 兼容前缀挂载（/client）
│       └── persist/doc.go                 [契约] 存储适配器根；memory/ postgres/ redis/ [预留]
│
├── packages/harness-mesh/                 L1 开源 DSH 插件套件（TypeScript）            → 4A
│   ├── README.md                          包清单、依赖方向、红线、验收
│   ├── harness-shared/{README.md, src/contracts.ts}   [契约] 全部中立 TS 接口
│   ├── harness-account/README.md          [预留]
│   ├── harness-devicenet/README.md        [预留]
│   ├── harness-gatekeeper/README.md       [预留]
│   ├── harness-headless-control/README.md [预留]
│   ├── harness-remote-session/README.md   [预留]
│   ├── harness-remote-files/README.md     [预留]
│   ├── harness-remote-workspace-ui/README.md [预留]
│   └── harness-devicenet-panel/README.md  [预留]
│
├── runtime/                               容器内 /opt/harness 资产规范
│   ├── README.md                          布局与补丁叠加顺序
│   ├── base/README.md                     [预留 Dockerfile] 底座镜像分层 + cordis.base.yml 规范 → 2A
│   ├── serve/README.md                    [预留 bootstrap.mjs] fd3 引导契约            → 2A
│   └── overlay/
│       ├── README.md                      叠加包协议与校验规则
│       ├── overlay-manifest.schema.json   [契约] JSON Schema draft 2020-12
│       └── examples/{overlay-manifest.example.json, cordis.overlay.example.yml}
│
├── deploy/
│   ├── helm/harness-sandbox/              Helm Chart                                   → 3B/4B
│   │   ├── README.md  Chart.yaml  .helmignore
│   │   ├── values.yaml                    [契约] 值键冻结
│   │   └── templates/_helpers.tpl         [预留] 其余模板清单见 README
│   ├── docker/README.md                   [预留] 本地 L1 档 compose                     → 2B/2C
│   └── k8s/README.md                      [预留] seccomp / AppArmor / sysctl / 原始清单  → 3B/4B
│
├── api/openapi/README.md                  [预留] supervisor-v1 / control-v1 / mesh-v1.yaml
├── artifacts/README.md                    [预留] 运行时与叠加包锁文件 + 校验脚本         → 2A
├── test/README.md                         [预留] contract / fixtures / attack / e2e 布局
└── docs/architecture/01~08-*.md           架构宪章与规格书
```

---

## 2. 全局依赖红线

### 2.1 依赖方向图

```mermaid
flowchart TB
  subgraph CMD["cmd/*（装配层）"]
    CS["harness-supervisor"]
    CC["harness-control"]
    CI["harness-inner-bwrap"]
  end
  subgraph SUP["internal/supervisor/**"]
    SAPI["api / proxy (L4)"] --> SSLOT["slot (L3)"]
    SSLOT --> SL2["probe / sandbox / procs / resources / storage (L2)"]
    SL2 --> SL1["config / metrics / logredact (L1)"]
  end
  subgraph CTL["internal/control/**"]
    CAPI["api / compat (L5)"] --> CWAKE["wake (L4)"]
    CWAKE --> CL3["signal / scheduler / autoscale / webhook (L3)"]
    CL3 --> CL2["mesh / ice / grant (L2)"]
    CL2 --> CL1["config / auth / lease (L1)"]
    CPER["persist/* (adapters)"] -.implements ports.-> CL2
  end
  IB["internal/innerbwrap"]
  IP["internal/pkg/**"]
  SDK["pkg/sdk/**"]
  CS --> SAPI
  CC --> CAPI
  CC --> CPER
  CI --> IB
  SUP --> IP
  SUP --> SDK
  CTL --> IP
  CTL --> SDK
```

### 2.2 红线清单（违反即拒绝合并）

| # | 规则 |
|---|---|
| R1 | `internal/supervisor/**` 与 `internal/control/**` **互不 import**；二者只通过 `pkg/sdk/supervisorv1` 线协议通信。 |
| R2 | `pkg/**` 禁止 import `internal/**`；`internal/pkg/**` 只依赖标准库，禁止 import `pkg/sdk/**` 与任何 `internal/{supervisor,control,innerbwrap}`。 |
| R3 | `internal/innerbwrap` 只依赖标准库；`cmd/harness-inner-bwrap` 只依赖 `internal/innerbwrap`。 |
| R4 | 包内分层只能向下依赖，且仅限各 `doc.go` 中 Allowed 列出的包；同层依赖仅限：`sandbox → storage`、`resources → procs, probe`（supervisor L2）与 `compat → api`（control L5），且禁止反向。 |
| R5 | `internal/control/persist/**` 可 import 领域包；**任何领域包禁止 import `persist/**`**；只有 `cmd/harness-control` 装配适配器。 |
| R6 | 禁止任何包 import `cmd/**`；`cmd/**` 只装配，不写业务逻辑。 |
| R7 | 秘密全程使用 `internal/pkg/secret.Secret`；禁止通过环境变量、命令行参数、日志、磁盘传递秘密（例外：fd3 管道与 supervisor 控制通道）。 |
| R8 | `mode`、`pluginContext` 对开源仓是**不透明值**：只能透传，禁止解析业务字段。 |
| R9 | 零 SQLite 进共享存储；控制面持久化只允许 PostgreSQL / Redis / memory 适配器。 |
| R10 | 外层 bwrap 禁止 `--disable-userns`、`--ro-bind /proc`、任何 `/proc/*` 挂载；禁止 per-slot `RLIMIT_NPROC` 与 `RLIMIT_AS`。 |

---

## 3. 模块职责与输入输出契约

### 3.1 `cmd/`

| 入口 | 单一职责 | 输入 | 输出 | 允许依赖 |
|---|---|---|---|---|
| `harness-supervisor` | 按 `main.go` 注释顺序装配 supervisor 组件并作为 PID 1 运行 | 环境变量 / 配置文件 | 北向 `:8443` HTTP；槽位进程树 | `internal/supervisor/**`、`internal/pkg/**`、`pkg/sdk/supervisorv1` |
| `harness-control` | 装配控制面组件与存储适配器 | 环境变量 / 配置文件 | 北向 `:8080` HTTP（/v1、/v1/mesh、compat） | `internal/control/**`、`internal/pkg/**`、`pkg/sdk/**` |
| `harness-inner-bwrap` | 改写 DSH 传入的 bwrap argv 插入遮蔽后 `execve` 真 bwrap；失败以 `bwrap: ` 前缀退出（fail-closed） | argv、`$DSH_HOME` | `execve(bwrap)` | `internal/innerbwrap` |

### 3.2 `internal/supervisor/*`（Stage 2B）

| 包 | 层 | 单一职责 | 输入 → 输出 | 允许依赖 | 禁止 |
|---|---|---|---|---|---|
| `config` | L1 | 一次性加载并校验配置 | env/file → `Config` | stdlib、`supervisorv1` | 其他 supervisor 包 |
| `logredact` | L1 | 槽 stdout/stderr 逐行脱敏 | `[]byte` → `[]byte`；`io.Writer` 包装 | stdlib | 全部 internal |
| `metrics` | L1 | 冻结指标名、标签、桶、deletion-cost 权重 | 常量 | stdlib | — |
| `storage` | L2 | `mounts` 解析到存储根之下（防穿越）、目录准备（1000:1000 0700，零 chown）、`.harness-lock.json` fencing | `supervisorv1.Mount` → `MountPlan`；`LockFile` | `supervisorv1`、`internal/pkg` | 其他 supervisor 包 |
| `probe` | L2 | 启动能力探测 → `isolationLevel`、资源档、允许模式、`/readyz` 原因 | 系统 → `Result` | `config`、`supervisorv1`、`internal/pkg` | slot、proxy、api |
| `sandbox` | L2 | 外层 bwrap argv 纯函数（golden 测试）+ 环境变量白名单 + pasta netns | `OuterSpec` → `Argv` | `storage`、`config`、`supervisorv1`、`internal/pkg` | slot、procs、proxy、api |
| `procs` | L2 | spawn（Setpgid、Pdeathsig、fd3 ExtraFiles）、PID 1 子进程收割、SIGTERM/SIGKILL/cgroup.kill | `SpawnSpec` → `Group`、`ExitEvent` | `internal/pkg` | slot、sandbox、proxy、api |
| `resources` | L2 | R1 cgroup 委派 / R2 看门狗（PSS、pids、CPU）/ 超限事件 | `Group`+`Limits` → `Usage`、`Breach` | `procs`、`probe`、`supervisorv1`、`internal/pkg` | slot、proxy、api |
| `slot` | L3 | 状态机（`AllowedTransitions`）、生成三枚 token、fd3 交付、UDS 就绪、四重信号空闲判定 + 60s 二次确认、drain / revoke < 2s、容量汇总 | `EnsureRequest` → `Slot`、`Transition`、`Capacity` | L1、L2、`supervisorv1`、`internal/pkg` | proxy、api |
| `proxy` | L4 | `/v1/sandboxes/{id}/proxy/*` HTTP 流式 + WS → 槽 UDS；剥离/注入头；连接登记与批量关闭；流量计数 | HTTP → UDS；`Stats` | `slot`、`metrics`、`internal/pkg`、`supervisorv1` | sandbox、procs、resources、storage、api |
| `api` | L4 | 北向路由、鉴权（mTLS/bearer 常量时间比较）、幂等、`/readyz` | HTTP ↔ `supervisorv1` DTO | `slot`、`proxy`、`probe`、`metrics`、`config`、`internal/pkg`、`supervisorv1` | — |

### 3.3 `internal/control/*`（Stage 3）

| 包 | 层 | 单一职责 | 输入 → 输出 | 允许依赖 | 禁止 |
|---|---|---|---|---|---|
| `config` | L1 | 配置加载；秘密只以文件路径引用 | env/file → `Config` | stdlib、`pkg/sdk` | 其他 control 包 |
| `auth` | L1 | `Provider.Authenticate` 归一化主体；builtin 设备码配对签发 | `*http.Request` → `Principal` | `internal/pkg` | 其他 control 包 |
| `lease` | L1 | 单写者租约（易主 epoch 单调递增）+ 命名短锁 | key/holder → `Lease` | `internal/pkg` | 其他 control 包 |
| `mesh` | L2 | challenge+签名证明、注册、端点、就绪、心跳/代际 409、在线租约、设备列表、`ReadyEvent` | `Principal`+输入 → `Node` | `auth`、`lease`、`internal/pkg` | signal、wake、scheduler、api、compat、persist |
| `ice` | L2 | TURN REST 凭据（coturn `use-auth-secret`）+ Relay 地址 + `config_version` | `NodeID` → `[]Server`、`[]RelayService` | `internal/pkg` | 其他 L2+ |
| `grant` | L2 | 分享授权 + Ed25519 角色票据（供 supervisor 注入 `X-Harness-Role*`） | `Principal` → `Grant`、ticket | `auth`、`internal/pkg` | L3+ |
| `signal` | L3 | 校验作用域 → `Interceptor` → `Hub.Publish`；内嵌 WS Hub / Centrifugo 适配 | `Envelope` → `SendResult` | `mesh`、`auth`、`internal/pkg` | wake、scheduler、api、compat |
| `scheduler` | L3 | 意图调和、Bin-Packing、`RuntimeBackend`（SharedPool 经 `supervisorv1.Client`；AgentSandbox）、租约 epoch 下发 | `Intent` → `Placement`、`Observed` | `lease`、`mesh`、`pkg/sdk`、`internal/pkg` | `internal/supervisor/**`、signal、wake、api、compat、persist |
| `autoscale` | L3 | 快照 → KEDA metrics-api 载荷；写 `pod-deletion-cost`（in-cluster REST） | `Snapshot`+`Watermark` → `ScalerMetrics` | `pkg/sdk`、`internal/pkg` | 其他 control 包（经自有 `Source` 端口取数） |
| `webhook` | L3 | HMAC-SHA256 签名出站事件，至少一次投递 | `WebhookEvent` → HTTP | `controlv1`、`internal/pkg` | 其他 control 包 |
| `wake` | L4 | 暂存信令（TTL 30s）→ presence=waking → scheduler ensure → 新 bootId 就绪后重绑并补投；失败推 close+原因码 | `Envelope`、`ReadyEvent` → `Verdict` | `signal`、`mesh`、`scheduler`、`internal/pkg` | api、compat、persist |
| `api` | L5 | `/v1/*` 与 `/v1/mesh/*` 路由；`MeshHandler` 供 compat 复用 | HTTP ↔ `controlv1`/`meshv1` | 全部领域包（经接口）、`pkg/sdk`、`internal/pkg` | persist、`internal/supervisor/**` |
| `compat` | L5 | 在 `/client` 等前缀挂载同一 mesh handler；202→ok 映射；影子比对 | mux → mux | `api`、`auth`、`meshv1`、`internal/pkg` | 其他 |
| `persist/*` | 适配器 | `memory`（3A）、`postgres`、`redis`（3B）实现各领域 Repository 端口 | — | 领域包、`internal/pkg`（+ 经评审的驱动依赖） | 被领域包 import |

### 3.4 共享层

| 路径 | 单一职责 | 关键契约 |
|---|---|---|
| `internal/pkg/secret` | 秘密值类型，`%v`/`%s`/JSON 永远输出 `[REDACTED]` | `Secret`、`Generator`、`Revealer` |
| `internal/pkg/lifecycle` | 组件启停顺序与健康 | `Component`、`Health`、`Group` |
| `internal/pkg/clock` | 可注入时钟（空闲判定、租约、唤醒 TTL 的确定性测试） | `Clock`、`Ticker` |
| `internal/pkg/ids` | 强类型 ID 与 `NodeKey(tenantId,userId,nodeId)` | — |
| `internal/pkg/metrics` | 零依赖指标端口（手写 Prometheus 文本格式） | `Registry` |
| `internal/innerbwrap` | 内层遮蔽纯函数 | `Rewriter`、`Plan`、`DefaultMasks` |
| `pkg/sdk/supervisorv1` | Supervisor 北向线协议 | `EnsureRequest`… `Client` |
| `pkg/sdk/controlv1` | Control 北向线协议 + webhook | `SandboxIntent`、`NodeView`、`WebhookEvent`、`Client` |
| `pkg/sdk/meshv1` | 设备网格线协议（`/v1/mesh` 与 `/client` 字节一致） | 13+3 个端点的请求/响应 |

### 3.5 非 Go 目录

| 路径 | 职责 | 契约文件 |
|---|---|---|
| `runtime/base` | 底座镜像分层、`cordis.base.yml` 中立补丁 | README |
| `runtime/serve` | `bootstrap.mjs` fd3 引导 | README |
| `runtime/overlay` | 叠加包协议 | `overlay-manifest.schema.json` |
| `packages/harness-mesh/*` | L1 插件套件 | `harness-shared/src/contracts.ts` + 各 README |
| `deploy/helm/harness-sandbox` | Chart | `values.yaml` 键 |
| `deploy/docker`、`deploy/k8s` | 本地编排、节点安全配置 | README |
| `api/openapi` | 机器可读规格（由 Go 契约派生） | README |
| `artifacts` | 制品锁与校验 | README |
| `test` | 跨包测试布局 | README |

---

## 4. 第三方依赖准入

- 当前 `go.mod`：**零外部依赖**。
- 允许在评审后引入、且**只能**出现在以下位置的依赖：

| 依赖类别 | 允许位置 | 批次 |
|---|---|---|
| PostgreSQL 驱动 | `internal/control/persist/postgres` | 3B |
| Redis 客户端 | `internal/control/persist/redis` | 3B |
| WebSocket 实现（若标准库方案不可行） | `internal/supervisor/proxy`（仅透传无需解帧时优先 Hijack 直通）、`internal/control/signal` 的 embedded-ws Hub | 2B / 3A |

- 禁止：Prometheus 客户端库、K8s client-go、gRPC、任何 ORM、任何日志框架（用 `log/slog`）。
- TypeScript 包（`packages/harness-mesh/*`）依赖由 Stage 4A 按各 README「允许依赖」执行。

---

## 5. 分批开发与测试验收清单

> 执行者：Gemini Carbon / Gemini Neon。每批交付须：`gofmt` 无差异、`go vet ./...` 通过、`go test ./...` 通过、§6 import-lint 通过、无私有关键字。可并行的工作流已标注 `∥`。

### Stage 2A — 叠加包 + 无头引导 + UDS（08 规格 §4.8）

| 工作项 | 落点 | 验收 |
|---|---|---|
| 内层遮蔽 `Rewriter` 实现 + golden | `internal/innerbwrap`、`cmd/harness-inner-bwrap` | 只在最后一个 `--` 前插入；`/proc` 目标报错；argv 其余部分逐字保留 |
| `bootstrap.mjs` | `runtime/serve/` | fd3 读取后 `/proc/<pid>/fd/3` 不存在；`/proc/1/environ` 无 token |
| `cordis.base.yml` + 底座 Dockerfile | `runtime/base/` | 无 setuid；`readOnlyRootFilesystem` 可启动 |
| ∥ Gatekeeper U1（UDS）+ U2（supervisor 角色） | `packages/harness-mesh/harness-gatekeeper` | 槽内 `ss -lntp` 只剩 DSH 127.0.0.1 随机端口 |
| ∥ headless-control B1 修复 | `packages/harness-mesh/harness-headless-control` | 终端长任务时 `activeTerminals > 0` |
| ∥ 制品锁 + 校验脚本 | `artifacts/` | 校验失败退出非 0 |
| 攻防：Agent 读 `.credentials.yaml` 失败 | `test/attack/` | ✅ |

### Stage 2B — Go Supervisor

| 工作项（建议并行切分） | 落点 | 验收 |
|---|---|---|
| ∥ A：`config`、`logredact`、`metrics` 注册表实现（`internal/pkg/metrics`） | 对应包 | 单测；脱敏规则覆盖 token=/Bearer/Cookie/dsh-auth- |
| ∥ B：`storage`（穿越防护、锁文件 fencing）、`sandbox`（argv golden、禁止项）、`probe` | 对应包 | golden 覆盖 shared / isolated / 三种 mode；`ErrProcOvermount`、`ErrStaleEpoch` 用例 |
| ∥ C：`procs`、`resources`（R1/R2） | 对应包 | 子进程收割无僵尸；看门狗超限事件 |
| D：`slot`（依赖 A~C） | `internal/supervisor/slot` | 状态机非法迁移被拒；空闲判定需两次满足；撤权 < 2s（`clock` 注入测试） |
| E：`proxy`、`api`、`supervisorv1` HTTP 客户端 | 对应包 + `pkg/sdk/supervisorv1/client_http.go` | `test/contract` 往返；WS 透传；撤权时 WS 收到 1008 |
| F：`cmd/harness-supervisor` 装配 + `deploy/docker` | — | 8 槽并发拉起；`kill -9` supervisor 后无孤儿 |
| 攻防套件 | `test/attack/`（`//go:build attack`） | 邻居 UDS 不可达、邻居路径不存在、kill 邻居无 PID、fork 炸弹 / 内存炸弹只影响本槽 |

### Stage 2C — 双通道实测

| 工作项 | 验收 |
|---|---|
| 桌面客户端经 DeviceNet 连云主机槽 | `/api/*`、`remote.mux`、`terminal/*`、`/sidebar/*`、`/sidebar/ws/*` 全可用 |
| 托管智能体经 `control/bootstrap` + proxy 跑完整 Turn | `autonomous_agent` 调 `terminal/*`、`settings/*` 返回 403 |
| 空闲休眠 | 30min 无活动自动 Suspended；四重信号任一活跃不休眠 |

### Stage 3A — Mesh 控制面 + compat

| 工作项 | 落点 | 验收 |
|---|---|---|
| ∥ `auth`（builtin + jwt-jwks + introspect）、`lease` + `persist/memory` | 对应包 | 主体归一化；epoch 单调 |
| ∥ `mesh`、`ice`、`grant` | 对应包 | 签名证明；409 代际；TURN 凭据与 coturn 互通 |
| `signal`（embedded-ws Hub）、`webhook` | 对应包 | 跨副本投递（memory 单副本即可）；签名可被 `controlv1.WebhookVerifier` 验证 |
| `api`（/v1/mesh）+ `compat`（/client）+ `meshv1` 客户端 | 对应包 | `test/fixtures/mesh` 影子流量逐字段比对零差异；双前缀字节一致 |

### Stage 3B — Sandbox 调度 + 双锁漂移

| 工作项 | 验收 |
|---|---|
| `scheduler`（Packer、SharedPool 后端、意图调和）、`/v1/intents` | 意图变化 ≤ 1 个调和周期生效 |
| `persist/postgres`、`persist/redis`（经依赖评审） | 多副本无状态；任一副本可服务任一请求 |
| 双锁：lease epoch + `.harness-lock.json` | 旧 epoch ensure 被拒（`stale_epoch`）；删除 Pod 后 30s 内在新 Pod 恢复，零脑裂 |
| `controlv1` HTTP 客户端 | `test/contract` 往返 |

### Stage 3C — 唤醒 + 扩缩容

| 工作项 | 验收 |
|---|---|
| `wake`（安装为 `signal.Interceptor`） | Suspended 节点信令 → 202 `{waking, retry_after_ms:1500}`（compat 前缀为普通 ok）；P95 ≤ 1.5s 补投；新 bootId 绑定；失败推 close+原因码 |
| `autoscale`（metrics-api + deletion-cost） | 水位扩容；缩容先 drain；无活跃会话被杀 |

### Stage 4A — 开源插件套件

| 工作项 | 验收 |
|---|---|
| `harness-shared` → `harness-account` → `harness-devicenet` / `harness-gatekeeper` / `harness-headless-control` → `harness-remote-*` / `harness-devicenet-panel` | 各包 README 验收清单；L0+L1 社区开箱流程全通；`harness.dsh.v2` 与旧标识双向互通 |

### Stage 4B — Helm 与发布

| 工作项 | 验收 |
|---|---|
| `deploy/helm/harness-sandbox/templates/*`、`deploy/k8s/security/*` | `helm lint`；L0 / L1 两档 `helm template` 合法；kind 端到端（安装 → intent → Ready → 漂移 → 扩缩容） |
| `api/openapi/*.yaml` | 与 Go 契约一致性测试 |

---

## 6. 编码与 CI 约定

1. **实现文件命名**：在既有包内新增 `<topic>.go` 与 `<topic>_test.go`，不得改动 `doc.go` 中的职责与红线描述；`types.go` / `client.go` 中的已冻结签名只增不改。
2. **错误**：包级哨兵错误（已在契约中声明的优先复用），`fmt.Errorf("...: %w", err)` 包装；HTTP 层统一映射到 `supervisorv1.Error` / `controlv1.Error`。
3. **上下文**：所有可能阻塞的方法首参 `context.Context`；禁止包级可变全局状态（契约中的 `var` 常量表除外）。
4. **时间**：业务逻辑只用注入的 `clock.Clock`。
5. **日志**：`log/slog`；禁止输出请求体、token、Cookie；槽输出必须经 `logredact`。
6. **import-lint（CI 必跑）**：以 `go list -deps` 校验 §2.2 R1~R6；以关键字扫描（私有平台名 / 私有插件前缀清单由 CI 秘密变量提供）阻断私有概念入仓。
7. **测试**：单元测试只依赖标准库；需特权的用例用 `//go:build attack` / `e2e` 隔离。

---

## 7. 契约变更流程

1. 实现中发现契约不足 → 开发模型在 PR 描述中写明「契约变更提案」（变更点、原因、影响包）并**暂停该部分实现**；
2. 由架构设计角色（Claude Opus 5.5）评审并更新 08 规格 / 本文件 / 对应契约文件；
3. 契约合入后，开发模型继续实现。

纯新增且不改变依赖方向的私有辅助类型（包内未导出）不需要走此流程。
