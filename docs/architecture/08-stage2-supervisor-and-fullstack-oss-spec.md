# 08 - Stage 2 多实例楼管与全家桶开源中间件定稿规格书

> 状态：**定稿（Architecture Frozen）**　日期：2026-12-31　架构设计：Claude Opus 5.5
> 适用范围：`harness-sandbox` 开源仓 Stage 2（多实例楼管 `harness-supervisor` + 无头叠加包契约）、Stage 3（统一控制中心 `harness-control`）、Stage 4（开源 DSH 插件套件 `harness-mesh` 与 Helm Chart）。
> 施工地图：工程目录、包级职责与依赖红线见仓库根目录 [`ARCHITECTURE_DIRECTORY.md`](../../ARCHITECTURE_DIRECTORY.md)。
> 研发分工铁律：本规格书与目录契约由 Claude Opus 5.5 定稿；**此后所有具体开发、测试、调试统一交由 Gemini Carbon / Gemini Neon 执行**，如需变更契约须回到架构评审。

本规格书由 Stage 2 只读源码推演 + 本机内核实测报告归档而成。为保证本仓 100% 中立可独立开源，归档时做了以下规范化：

- 任何上游业务平台统一称为 **「上游业务平台（Upstream Platform）」**，其私有业务插件集合统一称为 **「企业私有叠加包（Enterprise Overlay）」**；本仓代码与文档不得出现任何私有平台名、私有插件名或私有仓库路径。
- 证据行号只保留**开源上游**（官方 `@deepseek-ai/dsh` 0.2.x 各子包、MIT 协议 `devicenet` SDK）的引用；私有前身插件只描述其能力与改造结论。
- 原报告中的 `cloudUrl` / `userInfo` 等字段在开源北向契约中统一更名为 `controlPlaneUrl` / `principal`。

---

## 0. 执行摘要

### 0.1 十条反直觉的内核 / 源码真相（全部经本机实测）

| # | 真相 | 架构后果 |
|---|---|---|
| T1 | 嵌套 bwrap 本身不是问题；**外层只要对 `/proc` 做了任何遮蔽（overmount），内层 `--proc /proc` 必然 `EPERM`**（`bwrap: Can't mount proc on /newroot/proc: Operation not permitted`）。外层用全新 `--proc /proc` 且不在其下再挂任何东西，3 层嵌套都 OK。 | 外层 profile 严禁遮蔽 `/proc` 子路径；K8s 默认 masked `/proc` 卡住的是**外层**，不是内层。 |
| T2 | 默认 Docker/K8s（RuntimeDefault seccomp + 默认 AppArmor + masked `/proc`）下非特权 bwrap 第一层就失败：seccomp 拒 `unshare` → AppArmor 拒 `mount`（`Failed to make / slave`）→ masked `/proc` 拒 `mount proc`。 | K8s 上只有两条路：`hostUsers:false + procMount: Unmasked`（L0）或 `privileged: true + runAsUser: 1000`（L1）。 |
| T3 | bubblewrap ≥ 0.11 已彻底移除 setuid 模式（`setuid use of bubblewrap is not supported`）。 | 只能走非特权 UserNS。 |
| T4 | `RLIMIT_NPROC` 按 init userns 下的 kuid **全节点共享计数**；槽 A 占满后槽 B 连 `bwrap` 都起不来。 | **禁止 per-slot `RLIMIT_NPROC`**，改用 cgroup `pids.max` 或用户态 pids 看门狗。 |
| T5 | 同 kuid 槽位间，抽象命名空间 UDS（`\0name`）与 loopback TCP 均可互连（mount ns 对其无效）。 | 真正的未鉴权残余面是 Agent 自起的 dev server / Redis / Jupyter；高敏池需每槽独立 netns（pasta）。 |
| T6 | DSH 内层沙箱 profile 是 `--ro-bind / /`（`dsh-sandbox-local/src/profiles.ts:17`），Agent Bash 能读到 `$DSH_HOME/.credentials.yaml` 中签发 `dsh-auth-*` Cookie 的 HMAC 主密钥（`dsh-client-connection/src/browser-auth.ts:182-199`、`dsh-credentials-local/src/index.ts:61`），可自签 Cookie 绕过 Gatekeeper ACL。 | 用 DSH 官方 `runnerCommand` 配置口注入遮蔽包装器 `harness-inner-bwrap`。**Stage 2 一号安全阻断项。** |
| T7 | DSH WebServer 不支持 UDS（`dsh-host-webserver/src/index.ts:358-367,621`：`host` 必须是 IP 字面量）；但 Gatekeeper Direct 入口改 UDS 只需约 15 行；且 Gatekeeper ACL 只放行 `/api*`、`/sidebar*`，`/internal/control/*` 不可达。 | 新增 `supervisor` 角色控制通道（约 40 行），不 patch DSH WebServer。 |
| T8 | client 插件会被 `dsh-client-modules` `readFileSync` 成 Buffer 常驻（`src/index.ts:654,1100,1112`），但不在 V8 中求值；全量约 21.8 MB。桌面端完整 DSH Host 实测 RSS 272 MB。 | 剥离 UI 插件省约 22 MB RSS；单槽预算按 **260~350 MB/槽（不含 LSP）** 规划。 |
| T9 | DeviceNet 是纯 JS（libp2p + werift），零 `.node` 原生模块；依赖闭包 98 包 / 62.9 MB。原生件全部来自上游 DSH（node-pty、sharp、@napi-rs/canvas、koffi）。 | 叠加包无需多架构原生编译；底座镜像负责原生件。 |
| T10 | 上游 `dsh-mnemon` 插件用 `node:sqlite` 读写 `.db`，并依赖不随插件分发的外部 Go 二进制（数据默认 `~/.mnemon`）。 | 与「零 SQLite 进 NFS」宪章冲突：`autonomous_agent` 禁用，`cloud_host` 仅在数据目录指向本地盘时启用。 |

两个必须在 Stage 2A 修复的前序缺陷：

- **B1**：无头控制插件 runtime-tracker 调用上游 `terminalController.list()` 未传 `sessionId`（上游签名 `list(sessionId)`，`dsh-api-terminal-controller/src/index.ts:179-183`），导致 `activeTerminals` 恒为 0 → 终端长编译被误判空闲。
- **B2**：桌面 profile 默认 `defaultPreset: danger-full-access`，云端 Overlay 必须覆盖为 `workspace-write` 并硬拒提权。

### 0.2 定型（一句话）

**模型 1A（单一非 root UID 1000，NFS 零 chown）+ 每槽外层 bwrap（全新 `/proc`、不遮蔽 `/proc`、不禁 userns）+ 内层 DSH bwrap 经 `runnerCommand` 遮蔽包装器强制启用 + Gatekeeper UDS 唯一入口 + `supervisor` 控制通道 + fd3 内存交付密钥 + cgroup 可写则委派、不可写则用户态看门狗；托管智能体池默认开启 pasta 每槽 netns。**

### 0.3 已拍板决策

| 抉择 | 定稿 |
|---|---|
| K8s 安全基线 | Stage 2~3 默认 **L1 务实档**（`privileged: true` + `runAsUser: 1000` + `runAsNonRoot` + 剥离 setuid + 只读根），满足前提的集群可切 **L0 目标档**；Helm 同时提供两套模板。 |
| 每槽 netns（pasta） | `autonomous_agent` **默认开**；`cloud_host` 默认关、可选开。 |
| DeviceNet 控制面归属 | Stage 3 **整体迁入 `harness-control`**：协议线兼容（`compat` 层）、存储一次迁移、上游业务平台只保留 `AuthProvider` 适配 + 业务意图。 |

---

## 1. Linux 内核隔离：嵌套沙箱与 UID/NFS 漂移

### 1.1 DSH 0.2.x 内层沙箱源码链路（上游开源）

| 环节 | 源码 | 事实 |
|---|---|---|
| Linux 选择链 | `dsh-sandbox-local/src/index.ts:179` | `linux: ['bwrap', 'landlock']`，全失败 fail-closed（`:547-548` 抛 `SandboxUnavailableError`）。 |
| bwrap 探针 | 同文件 `:87-93` | 进程生命周期只探测一次并缓存。 |
| bwrap 实参 | 同文件 `:367` + `profiles.ts:16-23` | `--ro-bind / / --dev /dev --unshare-pid --proc /proc --die-with-parent [--tmpfs /tmp --bind <root> <root>...]`；无 `--unshare-net`、无遮蔽。 |
| Landlock 退路 | `profiles.ts:30-36` | `landlock-run --ro / --rw /dev/null /tmp <roots>`；**无 PID 隔离**，旧 ABI 仅部分强制。 |
| **运维覆盖口** | `index.ts:63-82`（`runnerCommand` / `runnerFailureSignatures`）、`:346-353` | 配置后跳过探测与 Landlock 退路，直接 `[...runnerCommand, ...bwrapProfileArgs(policy), '--', ...argv]`，`enforcement: 'full'`。官方支持、零代码改动的注入点。 |

### 1.2 嵌套实测矩阵（摘要）

容器安全配置（uid 1000）：A 默认 → `No permissions to create a new namespace`；B 关 seccomp → `Failed to make / slave`；C 再关 AppArmor → `Can't mount proc`；D 再放开 systempaths → ✅。

D 配置下外层 profile 实验：

| # | 外层 | 内层 DSH 结果 |
|---|---|---|
| 5 | `--unshare-user --uid 1000 --unshare-pid --unshare-ipc --unshare-uts --proc /proc --tmpfs /tmp --new-session` | ✅ |
| 6 | 外层加 `--ro-bind /dev/null /proc/kcore` | ❌ `Can't mount proc` |
| 7 | 外层加 `--tmpfs /proc/sys` | ❌ `Can't read /proc/sys/kernel/overflowuid` |
| 8 | 外层加 `--disable-userns` | ❌ 嵌套深度 ENOSPC → 内层退化 Landlock |
| 9 | 外层加 `--cap-drop ALL` | ✅ |
| 10 | 外层 `--ro-bind /proc /proc`（不新建 proc） | ❌ 且外层看到容器内全部进程（PID 泄漏） |
| 11 | 3 层嵌套 | ✅ |

机理：非 init userns 内挂 proc 走 `mount_too_revealing()`，要求当前 mount ns 内存在一个**完全可见**（子路径无 overmount）的 proc。外层的 `/proc/*` overmount 在子 userns 视角是 `MNT_LOCKED` → `EPERM`。

### 1.3 外层 profile 定稿（由 `internal/supervisor/sandbox` 纯函数生成）

```text
bwrap
  --unshare-user --uid 1000 --gid 1000
  --unshare-pid --unshare-ipc --unshare-uts --unshare-cgroup-try
  [--unshare-net]                               # 仅 network=isolated（pasta）
  --die-with-parent --new-session
  --ro-bind / /
  --dev /dev --proc /proc                       # 全新 proc；严禁再挂 /proc/xxx
  --tmpfs /tmp --size <tmpBytes> --perms 1777
  --tmpfs /run
  --bind  <hostSlotRun>   /run/harness/slot     # 0700，仅含 gatekeeper.sock
  --bind  <root>/dsh-home  /home/sandbox/.dsh
  --bind  <root>/workspace /home/sandbox/workspace
  [--bind <root>/shared   /home/sandbox/clouddrive]
  --tmpfs /home/sandbox/.cache --tmpfs /home/sandbox/.npm
  --setenv HOME /home/sandbox --setenv DSH_HOME /home/sandbox/.dsh ...   # 白名单 env，不含任何秘密
  --chdir /home/sandbox/workspace
  -- /opt/harness/node/bin/node --max-old-space-size=<heapMiB> --import /opt/harness/serve/bootstrap.mjs \
     /opt/harness/dsh/lib/bin.js web --patch /opt/harness/overlay/cordis.overlay.yml \
     [--patch /opt/harness/overlay/cordis.mode.<mode>.yml] --host 127.0.0.1 --port 0 --no-open
```

**硬禁止项（ArgvBuilder 必须返回错误）**：`--disable-userns`（#8）；`--ro-bind /proc`（#10）；任何目标位于 `/proc/` 之下的挂载（#6/#7）。

### 1.4 内层遮蔽包装器 `harness-inner-bwrap`

Overlay 补丁通过 `runnerCommand: ['/opt/harness/bin/harness-inner-bwrap']`、`runnerFailureSignatures: ['bwrap: ']` 注入。包装器读取 DSH 传入的 bwrap 实参，在**最后一个 `--` 之前**插入遮蔽，再 `exec bwrap`：

```text
--ro-bind /opt/harness/empty  $DSH_HOME/.credentials.yaml   # Cookie HMAC 主密钥、API Key
--tmpfs   /run/harness                                       # Gatekeeper UDS 与控制面不可见
--tmpfs   $DSH_HOME/storages/<headless-control 凭据域>        # 平台 accessToken 落盘域（如有）
```

价值：① 堵住 T6；② 设定 `runnerCommand` 后不再静默退化到 Landlock，等价于「强制 bwrap，否则 fail-closed」。

### 1.5 密钥交付：fd3 内存管道

实测：`delete process.env.X` 后 `/proc/self/environ` 依然可见；外层 bwrap 的 PID 1 继承完整 env，槽内未进内层沙箱的进程（Owner 终端、MCP stdio、LSP）都能读 `/proc/1/environ`。规则：

1. **秘密只经 fd3 一次性 JSON 交付**：Supervisor 写 `{"v":1,"gatekeeperToken":…,"supervisorToken":…,"internalToken":…,"socket":"/run/harness/slot/gatekeeper.sock"}` 后立即关闭写端；
2. `bootstrap.mjs` 读到 EOF 后放入 `globalThis[Symbol.for('harness.secrets')]` 并关闭 fd3；
3. 交给 bwrap 的 env 只含白名单；Gatekeeper 与无头控制插件各新增一个 token 读取来源（约 10 行）。

### 1.6 槽位间残余攻击面

| 编号 | 面 | 是否封死 | 处置 |
|---|---|---|---|
| P1 | 邻居文件 | ✅ mount ns | 只 bind 本槽目录；任何共享可写挂载等于全开 |
| P2 | 抽象命名空间 UDS | ❌ | pasta netns；或 Landlock ABI 6（内核 ≥ 6.12） |
| P3 | loopback TCP | ❌ | DSH/Gatekeeper 有鉴权；Agent 自起服务 → pasta |
| P4 | `RLIMIT_NPROC` | ❌ 节点级共享 | 删除 per-slot NPROC；cgroup `pids.max` / 看门狗 + `podPidsLimit` |
| P5 | 信号 / ptrace / `/proc/<pid>/root` | ✅ 前提：`--unshare-pid` + 全新 proc | 严禁 #10 |
| P6 | SysV IPC / mq / `/dev/shm` | ✅ | — |
| P7 | inotify / userns 计数 | ❌ 耗尽型 DoS | 节点调大 sysctl；监控 fs-watch 失败率 |
| P8 | TIOCSTI | ✅ `--new-session` | — |
| P9 | 内存/CPU 吵闹邻居 | ❌（无委派时） | §4.6 资源三档 |
| P10 | `oom_score_adj` | 仅合作式 | 只防失控 |

### 1.7 UID 模型与降级阶梯

选定 **1A：单 UID 1000 + 每槽 ns**。非特权进程写 `uid_map` 只能写一行 `<inside> <自己的 uid> 1`，因此槽内 1000 → 容器 1000 → NFS 看到 1000，跨 Pod 漂移 0 chown / 0 EACCES。动态 UID（1B）需要 `CAP_SETUID`（K8s 对非 root 不下发 ambient caps）且与漂移冲突，弃用。

| 档 | 名称 | Pod 安全配置 | 何时用 |
|---|---|---|---|
| L0 | 目标档 | `hostUsers:false` + `procMount: Unmasked` + Localhost seccomp（放行 `unshare/clone(NEWUSER)/mount/umount2/pivot_root/setns`）+ AppArmor Localhost（含 `userns,` `mount,`）+ `runAsUser:1000` + `drop: [ALL]` | K8s ≥ 1.33、内核 ≥ 6.3，卷支持 idmap（**NFS 不支持**，CephFS 需 ≥ 6.7） |
| L1 | **务实档（Stage 2~3 默认）** | `privileged: true` + `runAsUser: 1000` + `runAsNonRoot` + `readOnlyRootFilesystem` + 镜像 `find / -perm -4000 -exec chmod u-s {} +` | 现网集群 |
| L1+ | 加强务实档 | 同 L1，Supervisor 以 root 启动完成 cgroup 子树委派后立即 `setresuid(1000)` + `PR_SET_NO_NEW_PRIVS` + 清空 bounding set | 需硬资源隔离 |
| L2 | 强隔离独享档 | 1 Pod = 1 槽（agent-sandbox / gVisor / Kata） | 高敏 / VIP |
| L3 | 应急降级 | 仅 `ALLOW_LANDLOCK_FALLBACK=true` 时外层不隔离、内层 Landlock | 仅开发联调；`autonomous_agent` 拒绝启动 |

NFS：export `rw,sync,root_squash`（不要 `no_root_squash`），目录属主 `1000:1000`、权限 `0700`。

---

## 2. 同 Pod 零横向扫描：UDS 拓扑

### 2.1 威胁模型

| 攻击者 | 目标 | 定型后 |
|---|---|---|
| 邻居槽 B | 槽 A Gatekeeper | UDS 位于槽 A 私有目录，B 的 VFS 中不存在 → 物理不可达 |
| 邻居槽 B | 槽 A DSH `127.0.0.1:port` | 已鉴权面（Cookie/launch token，B 读不到 A 的 dsh-home）；pasta 档下彻底不可达 |
| 邻居槽 B | 槽 A Agent 自起服务 | 仅 pasta 能解 |
| 槽 A 自己的 Agent（App-Locked） | 槽 A DSH `/api/*` | 内层遮蔽后无法伪造 Cookie（T6 修复） |
| 槽 A 自己的 Agent | 槽 A Gatekeeper UDS | 内层遮蔽 `/run/harness` → 不可见 |

### 2.2 改动清单

| 方案 | 改动 | 估算 | 结论 |
|---|---|---|---|
| U1 Gatekeeper Direct 入口改 UDS | `socketPath` 选项、启动前 unlink、监听后 `chmod 0600`；读 `HARNESS_GATEKEEPER_SOCKET` | ~20 行 | **2A 必做** |
| U2 `supervisor` 控制通道 | 新增 `role: 'supervisor'`（独立 token，仅限 `transport: direct-uds`）；ACL 放行 `/internal/control/*`；转发时注入内存 internal token | ~40 行 | **2A 必做** |
| U3 DSH WebServer 改 UDS | pnpm patch 上游 | ~50 行 + 每次升级重打 | 不采用 |
| N1 每槽 netns（pasta） | Go 起 pasta 绑定槽 netns，出网 NAT，拦截 `169.254.169.254` 与 K8s API | Go ~150 行 | `autonomous_agent` 默认开 |

### 2.3 定型拓扑

```mermaid
flowchart LR
  subgraph Pod["Pod（共享 netns，除非 network=isolated）"]
    SUP["harness-supervisor PID1 / 北向 :8443"]
    subgraph SlotA["槽 A：外层 bwrap（user/pid/ipc/uts/mnt ns）"]
      GK["Gatekeeper / listen /run/harness/slot/gatekeeper.sock 0600"]
      DSH["DSH WebServer 127.0.0.1:0 / Cookie 鉴权"]
      HC["headless-control /internal/control/*"]
      AG["Agent Bash（内层 bwrap，经遮蔽包装器）"]
    end
  end
  SUP -- "UDS + Bearer(supervisor token)" --> GK
  GK -- "进程内 Cookie，TCP 回环" --> DSH
  GK -- "supervisor 控制通道 + 内存 internal token" --> HC
  AG -. "看不到 /run/harness；读不到 .credentials.yaml" .-x GK
```

---

## 3. 开源底座 vs 无头叠加包装配契约

### 3.1 插件分类（云端无头）

| 类别 | 组件 | 云端无头 |
|---|---|---|
| 必须（Host 核心，L1 开源） | `harness-gatekeeper`、`harness-headless-control`、`harness-shared`、`harness-account` | ✅ 全模式 |
| | `harness-devicenet` | `cloud_host`、`standalone_pair` |
| | `harness-remote-session` / `harness-remote-files` | 仅 `cloud_host` / `standalone_pair` |
| 上游必须保留 | `dsh-api-terminal-controller`（`terminal/*`）、`dsh-better-sidebar`（`/sidebar/*`、`/sidebar/ws/*`）、`connection`、`webserver`、`modules` | ✅ |
| 上游 UI 行 | `dsh-web-app` 补丁中约 75 个 `ui-*` 行 | ❌ overlay `disabled: true` |
| UI 专属（Host 为空壳） | 设备面板、远程工作区 UI、登录/品牌 UI | ❌ 不加载 |
| 有暗坑 | `dsh-mnemon`（SQLite + 外部二进制） | `autonomous_agent` 关 |
| 企业业务能力 | 由企业私有叠加包提供 | 按 manifest 装载 |

> 上游 `dsh-headless` 是 one-shot bundle，不能作常驻服务；`harness-serve` = `dsh web` profile + overlay 补丁禁掉 UI 行。

### 3.2 原生件归属

`node-pty`、`sharp`、`@napi-rs/canvas`、`koffi`、`node-addon-system`（landlock-run）全部属于**开源底座镜像**；`sherpa-onnx`、`pnpm` 剔除；DeviceNet 零原生件。

### 3.3 `/opt/harness` 运行时布局（开源扩展协议）

```text
/opt/harness/
├── node/                  # 固定 Node 22.x（底座）
├── dsh/                   # 官方纯净 @deepseek-ai/dsh web composition（底座，含原生件）
├── bin/                   # harness-supervisor、harness-inner-bwrap、pasta（可选）
├── empty                  # 0 字节普通文件，供内层遮蔽 ro-bind
├── serve/bootstrap.mjs    # fd3 读密钥、process.title、未捕获异常上报（底座，开源）
├── base/cordis.base.yml   # 默认中立补丁（禁 UI、printUrl/surfaceContext 关、workspace-write、runnerCommand）
└── overlay/               # 只读挂载；可多层，按 manifest.order 叠加
    ├── overlay-manifest.json        # 必须通过 runtime/overlay/overlay-manifest.schema.json 校验
    ├── cordis.overlay.yml
    ├── cordis.mode.<mode>.yml       # cloud_host / autonomous_agent / standalone_pair
    ├── node_modules/                # 仅插件及其 external 依赖闭包
    └── plugin-packs/*.dsh-plugin.zip
```

`cordis.base.yml` / `cordis.overlay.yml` 关键行：

```yaml
- id: web-runtime
  config: { printUrl: false, surfaceContext: false, openBrowser: false }
- id: harness-dev-context
  disabled: true
- id: permission
  config: { defaultPreset: workspace-write }
- id: sandbox
  config: { runnerCommand: ['/opt/harness/bin/harness-inner-bwrap'], runnerFailureSignatures: ['bwrap: '] }
- id: ui-*            # 逐行 disabled: true（由打包器按 dsh-web-app 补丁自动生成）
- id: client-hmr
  disabled: true
- id: directory-picker-native
  disabled: true
- id: session-query-sqlite
  config: { path: ':memory:' }   # 零 SQLite 进 NFS
```

### 3.4 三种运行模式（同一镜像 + 启动参数）

Supervisor 只认中立参数 `mode` 与不透明 `pluginContext`；模式补丁由 overlay 提供。

| 开关 | `cloud_host` | `autonomous_agent` | `standalone_pair` |
|---|---|---|---|
| 启动者 | Supervisor 多槽 | Supervisor 多槽 | `dsh web --pair`（无 Supervisor，单实例） |
| DeviceNet 注册与 P2P | ✅ | ❌ | ✅ |
| mDNS | ❌ | ❌ | ✅ |
| Gatekeeper 默认角色 | Owner | App-Locked | Owner |
| 拒绝 danger-full-access 提权 | ✅ | ✅（锁 `workspace-write`） | 可配（默认 ✅） |
| `terminal/*` | ✅ | ❌（403） | ✅ |
| LSP | ✅ | ❌（按需） | ✅ |
| `dsh-mnemon` | 可选（本地盘） | ❌ | ✅ |
| 内层沙箱 runner | 包装器（强制 bwrap） | 包装器（失败即拒绝） | 可用即包装器，否则 Landlock |
| netns | shared（可选 isolated） | **isolated（pasta）** | 宿主 |

### 3.5 叠加包打包器规格（`pack:headless`，由叠加包所在仓实现）

1. 输入：lockfile + 插件白名单与模式表；
2. 只打 host 入口，丢弃 `lib/client.js` 与 `*.map`；
3. 按 `dsh.host.external` 收集外部依赖，`npm ci --omit=dev --ignore-scripts`；排除上游 `@deepseek-ai/*`（由底座提供，按 `engines.dsh` 校验）；
4. 插件包记录 sha256；
5. 确定性：`SOURCE_DATE_EPOCH` + `tar --sort=name --mtime=@$SOURCE_DATE_EPOCH --owner=0 --group=0 --numeric-owner` + `gzip -n -9` + 逐文件 `files.sha256`；版本号 `<semver>+<git short sha>`；
6. 体积预估：核心约 103 MB 解包 / tar.gz 30~35 MB；含 LSP 约 50~60 MB。

开源底座镜像自带：Debian bookworm-slim、Node 22、bubblewrap ≥ 0.9（非 setuid）、passt/pasta（可选）、git、ca-certificates、上游 DSH web composition 与原生件、`harness-supervisor`、`harness-inner-bwrap`、`bootstrap.mjs`、`cordis.base.yml`、L1 `harness-mesh` 插件套件。办公/OCR 工具链做成可选工具层镜像变体。

---

## 4. `harness-supervisor` 工程规格（Stage 2B）

### 4.1 包结构

见 `ARCHITECTURE_DIRECTORY.md` §3.2：`internal/supervisor/{config,probe,sandbox,slot,procs,resources,proxy,api,storage,metrics,logredact}` + `internal/innerbwrap`。

### 4.2 槽位状态机

```mermaid
stateDiagram-v2
  [*] --> Free
  Free --> Preparing: POST /v1/sandboxes（ensure）
  Preparing --> Starting: 目录锁 OK + 挂载就绪
  Starting --> Ready: UDS connect + runtime-state 200（≤ 10s）
  Starting --> Failed: 超时 / 进程退出
  Ready --> Busy: activeTurns>0 或活跃流>0 或终端/CPU 活跃
  Busy --> Ready: 全部归零
  Ready --> Draining: 空闲满阈值且二次确认 / POST drain / Pod SIGTERM
  Busy --> Draining: POST drain（等当前 Turn 完成，超时上限）
  Draining --> Stopping: headless drain 完成、DeviceNet 下线
  Stopping --> Free: 进程树回收 + 释放锁
  Ready --> Revoking: DELETE（force）
  Busy --> Revoking: DELETE（force）
  Revoking --> Free: <2s 断流 + 杀树
  Failed --> Free: 清理 + 退避
```

### 4.3 北向 API（Go 契约：`pkg/sdk/supervisorv1`）

鉴权：集群内 mTLS（推荐）或 `Authorization: Bearer <SUPERVISOR_API_KEY>`；全部接口以 `sandboxId` 幂等。

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/v1/sandboxes` | ensure：存在即返回（必要时唤醒），否则分配槽并拉起；幂等键 `sandboxId` + `generation` |
| GET | `/v1/sandboxes/{id}` | 状态、槽号、isolationLevel、资源用量、运行态快照 |
| POST | `/v1/sandboxes/{id}/drain` | 优雅排空 `{ "deadlineSeconds": 600 }` |
| DELETE | `/v1/sandboxes/{id}?force=true` | 撤权：<2s 断全部连接 + 杀进程树 + 释放锁 |
| ANY | `/v1/sandboxes/{id}/proxy/*` | 数据面透明反代（HTTP 流式 / WS Upgrade）→ 槽 Gatekeeper UDS |
| POST | `/v1/sandboxes/{id}/control/{auth,bootstrap}` | 受控转发到 supervisor 控制通道 |
| GET | `/v1/capacity` | `{ slotsTotal, slotsUsed, slotsWarm, activeTurns, draining, isolationLevel, memoryAvailableBytes }` |
| GET | `/v1/metrics` | Prometheus 文本格式 |
| GET | `/healthz` `/readyz` | `readyz` 在 Draining 或能力探测不满足时返回 503 |

`POST /v1/sandboxes` 请求体：

```json
{
  "sandboxId": "host_t1_u42_env7",
  "generation": 3,
  "mode": "cloud_host",
  "auth": { "controlPlaneUrl": "https://…", "accessToken": "…", "tenantId": "t1", "principal": { "id": "u42" } },
  "pluginContext": { "opaque": "原样透传给 headless-control" },
  "mounts": [
    { "kind": "dsh-home",  "source": "nfs://sandboxes/host_t1_u42_env7/dsh-home" },
    { "kind": "workspace", "source": "nfs://sandboxes/host_t1_u42_env7/workspace" },
    { "kind": "shared",    "source": "nfs://shared/clouddrive/t1/u42", "target": "/home/sandbox/clouddrive", "readOnly": false }
  ],
  "limits": { "memoryMiB": 1536, "cpuMilli": 1000, "pids": 512, "tmpMiB": 256, "heapMiB": 768 },
  "network": "shared",
  "lease": { "epoch": 17, "holder": "pod-abc", "expiresAt": "…" },
  "idle": { "suspendAfterSeconds": 1800 }
}
```

响应：`{ "sandboxId", "slot": 7, "state": "Ready", "isolationLevel": "L1", "proxyBase": "/v1/sandboxes/host_t1_u42_env7/proxy" }`。`auth` 只在内存中保存、经 supervisor 通道注入，绝不写日志与磁盘；`mounts.source` 只允许解析到配置的存储根目录之下（防路径穿越）。

数据面反代：对外剥离所有 `X-Harness-*`、`Authorization`、`Cookie`，再注入本槽 32 字节 `gatekeeperToken` 与由 `harness-control` 签名的角色头（`X-Harness-Role` / `X-Harness-User-Id` / `X-Harness-Allowed-*`）；WS 通过 `Transport.DialContext` 拨 UDS，每连接登记到槽 `liveConns`，撤权统一 `Close()`；计数 `inflightHTTP`、`liveWS`、`bytesIn/out`、`lastByteAt`。

### 4.4 指标（KEDA 与 pod-deletion-cost 共用）

```text
harness_slots_total / harness_slots_used / harness_slots_warm
harness_slot_state{state}
harness_active_turns
harness_live_streams
harness_slot_memory_bytes{slot} / harness_slot_pids{slot} / harness_slot_cpu_seconds_total{slot}
harness_isolation_level{level}
harness_start_duration_seconds（直方图）/ harness_revoke_duration_seconds（直方图）
harness_pod_deletion_cost       # active_slots*100 + active_turns*1000
```

### 4.5 南向协议（Supervisor ⇄ 槽内 `harness-serve`）

**启动握手**：① 宿主侧建 `/run/harness/slots/<n>/`（0700），`crypto/rand` 生成三枚 32 字节 token；② `exec.Cmd{Path: bwrap, Env: 白名单, ExtraFiles: [pipeR]}` + `SysProcAttr{Setpgid: true, Pdeathsig: SIGKILL}`，写 fd3 JSON 后关闭；③ 槽内 `bootstrap.mjs` 读 fd3；Gatekeeper 以 `socketPath` 启动；④ Supervisor 轮询 `connect(unix)` → `GET /internal/control/runtime-state` 200 即 Ready；stdout/stderr 经 `logredact` 写日志。

**零误杀休眠判定（四重信号全部满足 + 60s 二次确认才 `POST /internal/control/drain`）**：
1. `runtime-state.activeTurns == 0` 且 `draining == false`；
2. `liveWS == 0 && inflightHTTP == 0` 且 `now - lastByteAt ≥ idle`；
3. `activeTerminals == 0`（依赖 B1 修复）；
4. 槽内进程树最近 N 分钟 CPU 时间增量 < 阈值（读 PID ns 内 `/proc/<pid>/stat`）。

**进程树回收**：外层 `--die-with-parent` + `--unshare-pid`；正常停 SIGTERM → 进程组 → 10s 宽限；撤权 `kill(-pgid, SIGKILL)`，有 cgroup 时写 `cgroup.kill=1`；Supervisor 作为 PID 1 设 `PR_SET_CHILD_SUBREAPER` 并循环 `wait4(-1, WNOHANG)`。

**撤权 <2s 时序**：t0 标记 Revoking、拒绝新请求 → t0+50ms 关闭全部 `liveConns`（WS 1008 / TCP RST）→ t0+100ms 杀进程组 / `cgroup.kill` → 等 PID ns 清空 → 释放目录锁 → 回报；超过 1.5s 未清空告警（多为 NFS hard 挂起的 D 状态）。

### 4.6 单槽资源三档（启动时自动探测）

| 档 | 条件 | 内存 | CPU | 进程数 |
|---|---|---|---|---|
| R1 | `/sys/fs/cgroup` 可写且可委派 | `memory.max` + `memory.high` | `cpu.max` | `pids.max` |
| R2 | 不可写（多数非特权 Pod） | `--max-old-space-size` + 看门狗按 PSS（`smaps_rollup`）汇总，超限先 drain 再杀槽 | 后台 nice 10 | 看门狗统计 PID ns 进程数；`podPidsLimit` 兜底 |
| R3 | 兜底 | **不使用** `RLIMIT_AS`（V8/WASM 预留大块虚拟地址） | — | **禁用 per-slot `RLIMIT_NPROC`**（T4） |

### 4.7 能力探测（结果写入 `/v1/capacity.isolationLevel`）

1. `unshare(CLONE_NEWUSER)` 子进程试探；2. `bwrap --unshare-user --unshare-pid --proc /proc -- true`；3. 外层内再跑一次 DSH profile（验证嵌套）；4. `/sys/fs/cgroup` 写探测；5. `landlock-run --probe`；6. `pasta --version`。任一必需项失败且未声明 `ALLOW_LANDLOCK_FALLBACK=true` → 拒绝 `autonomous_agent`，`/readyz` 503 并说明原因。

### 4.8 Stage 2 批次与验收

| 批次 | 内容 | 验收（本机 Docker 模拟 L1） |
|---|---|---|
| **2A 叠加包 + 无头引导 + UDS** | 打包器（确定性 tar + manifest）；overlay 补丁；`harness-inner-bwrap`；`bootstrap.mjs`（fd3）；Gatekeeper U1 + U2；修 B1/B2 | 同一 tar 两次构建 sha256 一致；外层 + `harness-serve` 冷启动 <5s；槽内 `ss -lntp` 只剩 DSH 127.0.0.1 随机端口；Agent `cat $DSH_HOME/.credentials.yaml` 失败；`/proc/1/environ` 无任何 token |
| **2B Go Supervisor** | probe、sandbox argv（golden）、slot 状态机、proxy（HTTP+WS）、看门狗、metrics、drain/revoke | 槽 B 扫槽 A Gatekeeper 失败、读邻居路径不存在、`kill` 邻居无 PID、fork 炸弹只死自己、内存炸弹只杀本槽、撤权 <2s；8 槽并发拉起；Supervisor `kill -9` 后无孤儿 |
| **2C 双通道实测** | 双实例接入；桌面客户端侧边栏连云主机（`/api/*`、`remote.mux`、`terminal/*`、`/sidebar/*`、`/sidebar/ws/*`）；上游业务平台的托管智能体经 `control/bootstrap` + proxy 跑完整 Turn | 文件树/上传/Zip/fs-watch/Git/终端可用；`autonomous_agent` 调 `terminal/*`、`settings/*` 返回 403；空闲 30min 自动 Suspended，点击 1.5s 唤醒 |

---

## 5. 全家桶：DeviceNet 控制面 + Sandbox + 弹性扩缩容（Stage 3）

### 5.1 现状结论

- `devicenet` SDK（MIT）已有标准 Provider 接口：`DNDiscoveryProvider`、`DNTrustProvider`、`DNTransportProvider`、`DNRuntime`；传输含 libp2p TCP、circuit-relay-v2 白名单、werift WebRTC、mDNS / 手动发现、Make-Before-Break 升级。Relay = libp2p circuit-relay-v2 节点 + coturn。
- 端侧设备网络插件的控制面接口**已经是一个 13 方法的适配器**：`challenge / register / updateEndpoints / ready / token / iceServers / devices / signal / close / auditReport / terminalDetail / updateTerminalRemoteAccess / updateTerminalDisplayName`，外加终端上报 `register / heartbeat / close`。
- 既有 HTTP 线协议：`POST <prefix>/devicenet/{challenge,register,endpoints,ready,token,ice_servers,devices,signal,close,audit/report}`、`<prefix>/terminal/{detail,update}`、`<prefix>/terminal/report/{register,heartbeat,close}`，全 snake_case；`register` 返回 `control_plane{websocket_url,token,expires_at}`、`ice_servers`、`relay_urls`、`relay_services`、`config_version`；心跳间隔由服务端 `heartbeat_interval_seconds` 下发（默认 60s），`boot_id` 轮换、409 代际重注册。
- 服务端语义：在线注册表在 Redis（设备 TTL + 账号/路由/设备/身份/终端五把锁）；challenge nonce + 公钥签名证明；信令 = HTTP `signal` → 校验签名与作用域 → 发布到目标设备频道；TURN = REST 风格 HMAC-SHA1 临时凭据 `username="<exp>:<nodeId>"`；分享与权限；持久表覆盖设备、设备授权、网络会话及成员、连接、事件、TURN/Relay 服务配置。

结论：控制面可以**原样下沉**到 `harness-control`，且**无需改线协议**。

### 5.2 总体架构

```mermaid
flowchart TB
  subgraph OSS["开源全家桶（harness-sandbox）"]
    HC["harness-control（Go，无状态多副本）/ Mesh 控制面 + Sandbox 调度 + 扩缩容 + 粘性网关"]
    RELAY["devicenet-relay / circuit-relay-v2 + coturn 配置模板"]
    SUP["harness-supervisor（Go，每 Pod PID1）"]
    SDK["devicenet SDK + harness-mesh 端侧插件套件"]
    PG[("PostgreSQL：MeshNode / Grant / Intent")]
    RD[("Redis：在线租约 / 锁 / 信令扇出")]
  end
  subgraph PRIV["企业私有叠加包（纯业务，不在本仓）"]
    BIZ["知识库 / 数据源 / 业务智能体 / 模型网关 / SSO UI"]
  end
  UP["上游业务平台"]
  DESK["桌面客户端 desktop"] --> HC
  BYO["自备服务器 byo_server"] --> HC
  HC --> SUP
  SUP --> CS["cloud_sandbox / agent_sandbox 槽位"]
  HC --- PG
  HC --- RD
  DESK <-. "P2P / Relay" .-> CS
  DESK <-. "P2P / Relay" .-> BYO
  RELAY --- HC
  UP -- "AuthProvider（JWT/JWKS 或 introspect）+ Webhook + Intents" --> HC
  BIZ -. "调业务 API" .-> UP
```

`harness-control` 内部模块（Go 包见 `ARCHITECTURE_DIRECTORY.md` §3.3）：`mesh`（节点注册、challenge+签名证明、在线租约、拓扑）、`signal`（内嵌 WS Hub | Centrifugo 适配）、`ice`（TURN REST 凭据、Relay 下发）、`grant`（Owner / App-Locked / Guest 票据）、`scheduler`（Bin-Packing、RuntimeBackend SharedPool/AgentSandbox）、`wake`（信令拦截 Click-to-Wake）、`lease`（Redis 单写者租约 + fencing epoch）、`autoscale`（KEDA 指标、pod-deletion-cost 写回）、`auth`（`AuthProvider`）、`compat`（既有线协议兼容）、`webhook`（反向事件）。

### 5.3 四类节点统一为 `MeshNode`

```text
MeshNode {
  nodeId                // = 既有 terminal_id
  deviceNetId, publicKey
  kind                  // desktop | byo_server | cloud_sandbox | agent_sandbox
  owner { tenantId, userId }
  displayName, hostname, capabilities[], endpoints[]
  allowRemoteAccess
  presence              // online | offline | suspended | waking
  bootId, configVersion, lastSeenAt, leaseExpiresAt
  sandboxRef?           // 仅 sandbox 类：{ sandboxId, pool, intent: Active|Stopped|Revoked }
}
```

- `cloud_sandbox` Suspended 后 presence=`suspended`，**依然出现在设备列表**（带待机标记）；
- 主键 `(tenantId, userId, nodeId)`，天然支持一人多机；
- 上游业务平台不再保存设备表，只保存业务意图（归属、规格、配额）。

### 5.4 Click-to-Wake 闭环（信令层拦截，目标 1.5s）

```mermaid
sequenceDiagram
  participant D as 桌面客户端
  participant C as harness-control（signal + wake + scheduler）
  participant S as harness-supervisor
  participant N as 云沙箱节点
  D->>C: POST /v1/mesh/devicenet/signal (target = suspended 节点)
  C->>C: presence==suspended 且 intent==Active → 暂存信令（TTL 30s），presence=waking
  C-->>D: 202 { waking: true, retry_after_ms: 1500 }（compat 前缀下映射为普通 ok）
  C->>S: POST /v1/sandboxes (ensure，携带 lease epoch)
  S->>N: 拉起槽位（≈1.5s）→ Ready
  N->>C: register/ready（新 bootId）
  C->>N: 补投暂存信令 + 下发 ICE/Relay 票据
  N-->>D: answer（经信令频道）→ P2P 直连或 Relay
```

要点：暂存信令必须绑定目标的**新 bootId** 再投递（沿用 409 代际校验）；唤醒失败向发起方推送 `close` 事件并带原因码。

### 5.5 双锁漂移（跨 Pod 防脑裂）

一个沙箱同一时刻只能被一个 Pod 拉起，必须**同时**持有：

1. **控制面租约**：Redis 单写者租约（`lease` 包），每次易主 `epoch` 单调递增；
2. **存储目录锁**：沙箱存储根下 `.harness-lock.json`（`supervisor/storage` 包），记录 `{sandboxId, holder, epoch, generation}`；Supervisor 拒绝 `epoch` 小于锁文件记录值的 ensure（fencing）。

`harness-control` 在 `EnsureRequest.lease` 中下发 epoch；漂移时先 Revoke 旧 Pod（或等待旧租约过期），再以新 epoch 在新 Pod ensure。

### 5.6 弹性扩缩容（KEDA 水位）

- Supervisor `/v1/capacity` → `harness-control` 汇总为集群快照 → 以 **KEDA `metrics-api` scaler（HTTP JSON，零 gRPC 依赖）** 暴露水位指标；
- 水位策略：保持 `minWarmSlots` 空闲槽，`slotsUsed / slotsTotal` 超过目标水位扩容，低于阈值且稳定窗口满足后缩容；
- 缩容保护：`harness-control` 按 `active_slots*100 + active_turns*1000` 写回 `controller.kubernetes.io/pod-deletion-cost` 注解（in-cluster REST，零外部依赖），并对被选中 Pod 先 drain 再删除。

### 5.7 与上游业务平台的可插拔集成契约

```go
type Provider interface {
    Name() string
    Authenticate(ctx context.Context, r *http.Request) (Principal, error) // 失败返回 ErrUnauthenticated
}
type Principal struct { TenantID, UserID, Subject string; Roles []string; ExpiresAt time.Time }
```

| 部署 | AuthProvider | 说明 |
|---|---|---|
| 独立开源 | `builtin`：API Key（服务间）+ 内置 JWT（端侧，Ed25519 签发）；可选 `oidc` | 自带最小账号模型 |
| 接入上游业务平台（推荐） | `jwt-jwks`：验签上游下发的 JWT，从 claims 映射 `(tenantId, userId)` | 需上游提供 JWKS 端点 |
| 接入上游业务平台（兜底） | `introspect`：调上游用户信息接口，按 token 哈希缓存 60s | 改动最小，多一跳 |
| 兼容已发版客户端 | 上游薄代理把既有前缀转发到 `harness-control` 的 `compat` 前缀，透传原 token | 老客户端零升级 |

反向集成：`harness-control` 以带签名 Webhook 通知节点上下线、沙箱状态变化、计量事件；上游以 `POST /v1/intents` 表达业务意图（开关、配额、封禁）。

迁移顺序：① 实现 `compat` 并做影子流量比对；② 上游切为薄代理（只剩 AuthProvider 适配 + 业务意图）；③ 新版客户端 `ControlPlaneAdapter.baseUrl` 指向 `harness-control`；④ 一次性迁移在线表与设备持久表。信令后端可先用 `centrifugo` 适配器，内嵌 WS Hub 稳定后切换。

### 5.8 四层乐高插件分层（Stage 4）

```mermaid
flowchart TB
  L0["L0 原版 @deepseek-ai/dsh 0.2.x"]
  L1["L1 开源 harness-mesh 插件套件 / harness-shared · harness-account · harness-devicenet · harness-gatekeeper · harness-remote-session · harness-remote-files · harness-remote-workspace-ui · harness-devicenet-panel · harness-headless-control"]
  L2["L2 企业私有叠加包（不在本仓）/ SSO 适配 + meshAccount 桥 · 业务插件 · 品牌 UI"]
  L3a["L3 桌面壳"]
  L3b["L3 harness-sandbox 企业镜像"]
  SRV["服务端开源：harness-control + devicenet-relay + harness-supervisor"]
  L0 --> L1 --> L2
  L2 --> L3a
  L2 --> L3b
  L1 <-. "ControlPlaneAdapter / MeshAccountProvider" .-> SRV
```

**零耦合抽象接口（由 `harness-shared` 定义，契约文件 `packages/harness-mesh/harness-shared/src/contracts.ts`）：**

1. `MeshAccountProvider`（服务名 `ctx.meshAccount`，事件 `mesh/account-changed`）+ `whenSignedIn(ctx, mount)`——替换私有登录门控；默认实现 `harness-account`（设备码配对 / 无头注入 / 静态配置）。
2. `ControlPlaneAdapter`（服务名 `ctx.meshControlPlane`）= 13 个设备网络方法 + 3 个终端上报方法；`createHttpControlPlaneAdapter(account, { pathPrefix: '/v1/mesh' | '/client' })`，两种前缀线格式逐字节一致。
3. 无头控制一拆二：`harness-headless-control`（L1：`/internal/control/{auth,runtime-state,drain,sessions/:id/bootstrap}`、token 鉴权、runtime-tracker、bootstrap JSON 持久化、父子会话继承；事件 `harness/credentials-injected`、`harness/session-bootstrapped`，`pluginContext` 不透明；服务 `ctx.harnessSessionContext.resolve(sessionId)`）+ 企业桥接插件（L2，解释 `pluginContext`）。
4. 设备面板 `harness-devicenet-panel` 以 DSH 原生 slot + 原生 DOM 重写（600~900 行，唯一重写项）。
5. 跨设备协议标识：新增 `harness.dsh.v2` 为首选，握手协商并保留旧标识，保证与已发版客户端互通。

社区开箱流程：装原版 DSH → 装 `harness-mesh` 插件包 → 配置 `harness.controlPlaneUrl` 用设备码配对自建 `harness-control` → 自备服务器 `--pair` 入网 → 申请云主机由 `harness-supervisor` 拉起 `cloud_sandbox`；设备列表、P2P/Relay、远程会话/文件/工作区、休眠唤醒全部可用，全程不出现任何私有组件。

### 5.9 Stage 3 / Stage 4 批次

| 批次 | 内容 | 验收 |
|---|---|---|
| 3A Mesh 控制面 + compat | `auth`、`lease`、`mesh`、`ice`、`signal`（内嵌 Hub）、`compat`、`webhook`；内存存储适配器 | 影子流量逐字段比对零差异；challenge 签名证明、TURN 凭据与 coturn `use-auth-secret` 互通 |
| 3B Sandbox 调度 + 双锁 | `scheduler`（SharedPool 后端调 Supervisor SDK）、`lease` Redis 适配、`.harness-lock.json` fencing、`/v1/intents` | 旧 epoch ensure 被拒；Pod 被删后 30s 内在新 Pod 恢复，零脑裂 |
| 3C 唤醒 + 扩缩容 | `wake`（信令拦截 1.5s）、`autoscale`（KEDA metrics-api、deletion-cost） | Suspended 节点点击 P95 ≤ 1.5s 唤醒；水位扩缩容无活跃会话被杀 |
| 4A 插件套件 | `harness-mesh/*` 九个包 | L0 + L1 社区开箱流程全通 |
| 4B Helm 与发布 | `deploy/helm/harness-sandbox`（L0/L1 两套 securityContext、KEDA、RWX PVC、relay/coturn 可选子组件） | `helm lint` + kind 集群端到端 |

---

## 6. 风险与待确认项

| # | 风险 | 处置 |
|---|---|---|
| R1 | 目标集群 K8s 版本、内核、LSM、运行时版本未知 | 部署前探测；默认 L1 |
| R2 | NFS + `hostUsers:false`（idmap）不兼容 | L1 或切 CephFS（内核 ≥ 6.7） |
| R3 | 现网特权 root + RWO 单副本 | Helm 换 RWX + L1 |
| R4 | Ubuntu 24.04 `kernel.apparmor_restrict_unprivileged_userns=1` | 节点关闭该 sysctl，或下发带 `userns,` 的 AppArmor |
| R5 | `dsh-mnemon` SQLite + 外部二进制 | 云端默认关 |
| R6 | B1 / B2 | 2A 修复 |
| R7 | pasta 对 P2P 打洞与吞吐的影响 | 2C 实测，失败回落 Relay |
| R8 | 上游 DSH 0.2.3 对 `connection.admit` 的变更 | 锁定 `>=0.2.2-rc.5 <0.3.0`，升级走 CI 回归 |
