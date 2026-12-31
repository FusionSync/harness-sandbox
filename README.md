# harness-sandbox

**可独立开源的 DSH 全家桶中间件：DeviceNet 设备互联控制面与中继 + 多实例 Sandbox 楼管 + K8s 自动弹性扩缩容 + 四层乐高开源 DSH 插件套件**

`harness-sandbox` 以 **Go 1.23（零第三方依赖，仅标准库）** 编写服务端、以 **TypeScript** 编写端侧 DSH 插件，遵循「与任何私有业务平台 100% 零耦合」的开源标准：任何人只需原版 `@deepseek-ai/dsh` + 本仓组件，即可搭建自己的设备互联网络与多租户云沙箱服务；企业业务能力只能以外部「叠加包」形式按开放协议挂载。

| 能力 | 组件 | 说明 |
|---|---|---|
| **DeviceNet 设备互联控制面与中继** | `harness-control`（mesh / signal / ice / grant / console）+ circuit-relay-v2 / coturn 配置 | 四类节点（desktop / byo_server / cloud_sandbox / agent_sandbox）统一为 `MeshNode`；双锚点映射（`external_id` + `device_net_id == derive(public_key)`）、4 档渐进式权限引擎 + 4 套一键预设、内嵌 `/console` 开源控制台、内置 WS 信令、TURN REST 凭据、Relay 下发；兼容 `/v1/mesh` 与 `/client` 线协议 |
| **多实例 Sandbox 楼管** | `harness-supervisor`（每 Pod PID 1）+ `harness-inner-bwrap` + `bootstrap.mjs` | 单容器多槽：外层 bwrap（user/pid/ipc/uts/mnt ns）、内层 DSH 沙箱遮蔽主密钥、Gatekeeper 0600 UDS 唯一入口、fd3 内存交付密钥、零误杀休眠、撤权 < 2s |
| **K8s 自动弹性扩缩容** | `harness-control`（scheduler / lease / wake / autoscale）+ Helm Chart | Bin-Packing 调度、零依赖 Redis RESP2 分布式单写租约 + 存储锁双锁漂移零脑裂、信令拦截 < 1.5s 点击唤醒、KEDA 水位扩缩容与 `pod-deletion-cost` |
| **四层乐高开源 DSH 插件套件** | `packages/harness-mesh/*` | L0 原版 DSH → **L1 harness-mesh（9 个开源插件包）** → L2 企业叠加包（外部）→ L3 桌面壳 / 云镜像 |

---

## Quickstart（四种开箱方式）

### 1. 本地二进制快速启动（零第三方依赖）

前置条件：Go 1.23+（运行真实多槽隔离需 Linux `bubblewrap`）。

```sh
# 编译全部三个静态可执行文件
CGO_ENABLED=0 go build -o ./bin/harness-control ./cmd/harness-control
CGO_ENABLED=0 go build -o ./bin/harness-supervisor ./cmd/harness-supervisor
CGO_ENABLED=0 go build -o ./bin/harness-inner-bwrap ./cmd/harness-inner-bwrap

# 准备开发密钥文件（禁止将密钥写入命令行或环境变量）
mkdir -p /tmp/harness-dev
printf 'dev-admin-key=default:admin:admin,service,user\n' > /tmp/harness-dev/api-keys.txt
printf 'dev-supervisor-secret\n' > /tmp/harness-dev/sup-key.txt
chmod 0600 /tmp/harness-dev/api-keys.txt /tmp/harness-dev/sup-key.txt

# 启动 harness-control（单副本默认内存租约；自动挂载内嵌 /console 控制台，可通过 HARNESS_CONTROL_CONSOLE_ENABLED=false 关闭）
HARNESS_CONTROL_LISTEN_ADDR=":8080" \
HARNESS_CONTROL_AUTH_KIND="builtin" \
HARNESS_CONTROL_AUTH_API_KEYS_FILE="/tmp/harness-dev/api-keys.txt" \
HARNESS_CONTROL_SUPERVISOR_TOKEN_FILE="/tmp/harness-dev/sup-key.txt" \
HARNESS_CONTROL_COMPAT_PREFIXES="/client" \
./bin/harness-control
# 浏览器打开 http://127.0.0.1:8080/console 粘贴 API Key 或 JWT 即可查看总览 / 拓扑 / 节点与沙箱 / 权限模拟器 / 配对向导
# 如需多副本 Redis 分布式租约：追加 REDIS_ADDR="127.0.0.1:6379"（或 redis://:pass@host:6379/0）

# 另开终端启动 harness-supervisor 并注册到 harness-control
HARNESS_SUPERVISOR_LISTEN=":8443" \
HARNESS_SUPERVISOR_API_AUTH="bearer" \
HARNESS_SUPERVISOR_API_KEY_FILE="/tmp/harness-dev/sup-key.txt" \
HARNESS_STORAGE_ROOT="/tmp/harness-dev/storage" \
HARNESS_RUN_DIR="/tmp/harness-dev/run" \
./bin/harness-supervisor

# 将 supervisor 节点注册至控制面
curl -sS -X POST http://127.0.0.1:8080/v1/supervisors/register \
  -H 'Authorization: Bearer dev-admin-key' \
  -H 'Content-Type: application/json' \
  -d '{"pod":"sup-local-1","baseUrl":"http://127.0.0.1:8443","backend":"shared"}'
```

### 2. Docker Compose 一键全栈体验

内置 `bootstrap-secrets`（自动生成临时密钥）、`harness-supervisor`（L1 非 root UID 1000 + 只读根文件系统）与 `harness-control`：

```sh
docker compose -f deploy/docker/docker-compose.yml up --build

# 可选同时启用本地 coturn TURN 中继
docker compose -f deploy/docker/docker-compose.yml --profile turn up --build
```

验证健康检查：`curl -fsS http://127.0.0.1:8080/healthz` 与 `curl -fsS http://127.0.0.1:8443/healthz`。详见 [deploy/docker/README.md](deploy/docker/README.md)。

### 3. Helm 部署至 Kubernetes + KEDA 自动弹性扩缩容

Chart 支持 `L1`（通用 K8s 节点）与 `L0`（K8s >= 1.33 `hostUsers: false` + seccomp/AppArmor）两档安全配置，以及 KEDA `metrics-api` 水位扩缩容与 `pod-deletion-cost` 零中断缩容：

```sh
# 使用内置示例配置检查渲染结果
helm lint deploy/helm/harness-sandbox
helm template harness-sandbox deploy/helm/harness-sandbox

# 安装到集群（生产环境建议通过 existingSecret 注入密钥并配置 RWX 存储类）
helm upgrade --install harness-sandbox deploy/helm/harness-sandbox \
  --namespace harness-sandbox --create-namespace \
  --set control.replicas=2 \
  --set supervisor.securityProfile=L1 \
  --set storage.storageClassName=nfs-rwx \
  --set keda.enabled=true
```

详见 [deploy/helm/harness-sandbox/README.md](deploy/helm/harness-sandbox/README.md) 与 [deploy/k8s/README.md](deploy/k8s/README.md)。

### 4. 为原版 `@deepseek-ai/dsh` 打包并安装 `harness-mesh` 开源插件套件

将全部 9 个 `packages/harness-mesh/*` 插件编译为符合 `overlay-manifest.schema.json` 的确定性可重现叠加包（含 `overlay-manifest.json`、`cordis.harness-mesh.yml`、`files.sha256` 与 ESM 产物）：

```sh
# 1. 类型检查 + 确定性打包（输出至 /tmp，不污染源码树）
node packages/harness-mesh/scripts/pack-mesh-bundle.mjs --out /tmp/harness-mesh-overlay.tar.gz

# 2. 解压并校验 SHA-256 完整性
mkdir -p /opt/harness/overlay/harness-mesh
tar -xzf /tmp/harness-mesh-overlay.tar.gz -C /opt/harness/overlay/harness-mesh
(cd /opt/harness/overlay/harness-mesh && sha256sum -c files.sha256)

# 3. 挂载到原版 DSH 启动并配对到自建 harness-control
HARNESS_CONTROL_PLANE_URL="http://127.0.0.1:8080" \
dsh web --patch /opt/harness/overlay/harness-mesh/cordis.harness-mesh.yml
```

---

## 4 档渐进式权限接入与内嵌 `/console` 控制台

`harness-control` 内建统一 `ChainAuthorizer`（严格遵守 **Deny-Overrides：`Revocation / Banned / Deny > Push > JWT > Local`**），并提供 `viewer` / `collaborator` / `agent_locked` / `owner` 4 套一键预设与 7 项原子能力：

- **L0 Local**：本地内建 API Key、`--pair` 配对码与 `/v1/grants` 个人/群组/标签授权；
- **L1 零回调 JWT（推荐，~10 行接入）**：客户后端用自有 JWKS/OIDC 私钥签发短 TTL JWT 携带 `groups` 与 `peer_grants`，`harness-control` 零回调本地验签授权：

```js
// L1 Zero-Callback JWT (10 lines, Node.js)
import jwt from 'jsonwebtoken';
const token = jwt.sign({
  tenant_id: 'acme',
  user_id: 'bob',
  roles: ['user'],
  groups: ['team-eng'],
  peer_grants: [{ externalId: 'asset-gpu-01', preset: 'collaborator', protocols: ['dsh.v2'] }],
}, PRIVATE_KEY, { algorithm: 'RS256', keyid: 'k1', expiresIn: '15m' });
// 直接携带 Authorization: Bearer <token> 调用 harness-control，零回调客户后端
```

- **L2 事件推送 + `<2s` 秒撤**：通过 `PUT/DELETE /v1/grants/by-ref/{externalRef}` 幂等推送策略绑定（带单调 `revision`），并通过 `POST /v1/principals/{userId}/revoke` 瞬间压倒未过期 JWT 并踢断活跃 WS/代理会话；
- **L3 政企可选实时 Policy Webhook**：配置 `HARNESS_CONTROL_POLICY_WEBHOOK_URL` 与 `HARNESS_CONTROL_POLICY_WEBHOOK_SECRET_FILE`，自动启用 `<=1.5s` 超时、singleflight 并发合并、`HMAC-SHA256(ts + "." + body)` 签名、防 SSRF（禁重定向与私网/元数据 IP）以及「仅本人连自己设备非高危 60s SWR、其余 Fail-Closed」降级策略；
- **内嵌 `/console` 控制台**：基于 `web/console/`（React + TypeScript + Vite + Tailwind CSS + Radix UI / shadcn 风格组件 + Lucide + `@antv/x6` 拓扑画布，支持暗色/亮色主题，零外部 CDN）构建至 `internal/control/console/dist/` 并通过 Go `//go:embed all:dist` 内嵌于 `harness-control` 单二进制（`HARNESS_CONTROL_CONSOLE_ENABLED=true` 默认开启），不绕过任何鉴权，全部只消费公开 `/v1/*` API，包含 **Overview / Topology / Nodes & Sandboxes / Permissions & Simulator / Pairing & Quickstart** 5 个页面。详见 [09 规格书](docs/architecture/09-stage5-device-mapping-permissions-console.md)。

---

## 验证与测试

```sh
# Go 静态检查与全量并发竞争测试（含 Redis RESP2 租约、Helm AST、OpenAPI 3.1 对齐、脱敏门禁）
go vet ./...
go test -race ./...

# TypeScript 插件类型检查、M1-M4 验证与三层全栈跨语言 E2E（TS harness-mesh <-> Go harness-control <-> Go harness-supervisor）
node packages/harness-mesh/scripts/build-and-typecheck.mjs
node packages/harness-mesh/scripts/verify-harness-mesh-fullstack.mjs
node scripts/verify-fullstack-e2e.mjs
```

---

## 文档导航

| 文档 | 内容 |
|---|---|
| [**ARCHITECTURE_DIRECTORY.md**](ARCHITECTURE_DIRECTORY.md) | **权威施工地图**：全仓目录树、模块职责与输入输出契约、依赖红线、Stage 2~4 分批开发与测试验收清单 |
| [09 - Stage 5 双锚点设备映射、4 档渐进式权限引擎与内嵌控制台](docs/architecture/09-stage5-device-mapping-permissions-console.md) | `devicenet` + `harness-sandbox` 一体化定位、双锚点映射（`external_id` + `device_net_id`）、L0~L3 权限梯子与 4 套预设、Deny-Overrides、秒撤与 `/console` 规格 |
| [08 - Stage 2 楼管与全家桶开源中间件定稿规格书](docs/architecture/08-stage2-supervisor-and-fullstack-oss-spec.md) | 内核隔离实测与外层/内层 profile、UDS 拓扑、overlay 协议、Supervisor 工程规格、Mesh 控制面 + 调度 + 扩缩容、插件分层 |
| [api/openapi/README.md](api/openapi/README.md) | OpenAPI 3.1 机器可读接口规格（`control-v1.yaml` / `supervisor-v1.yaml`） |
| [packages/harness-mesh/README.md](packages/harness-mesh/README.md) | L1 开源 DSH 插件套件架构与包依赖图 |
| [01 - 终态统一节点模型、三种启动方案与开源三层解耦](docs/architecture/01-system-overview.md) | 总体模型 |
| [02 - 通信与连接协议终态](docs/architecture/02-protocol-and-channels.md) | DeviceNet 选路 + 三通道断线重放 + 原生透传 |
| [03 - 单容器多实例安全隔离与 Go PID-1 Supervisor](docs/architecture/03-multi-instance-isolation.md) | 隔离设计（per-slot `RLIMIT_NPROC` 已由 08 规格 T4 废止） |
| [04 - 存储规范与 UserNS 零 chown 漂移](docs/architecture/04-cloud-drive-storage.md) | 零 SQLite 进 NFS、个人云盘、防脑裂 |
| [05 - K8s 双轨弹性扩缩容与点击即唤醒](docs/architecture/05-autoscaling-and-lifecycle.md) | 扩缩容与生命周期 |
| [06 - 接口契约总表与演进路线图](docs/architecture/06-roadmap-and-contracts.md) | Phase 1~4 路线 |
| [07 - Stage 1 施工级规格书](docs/architecture/07-stage1-v2-protocol-and-agent-convergence-spec.md) | v2 帧协议、Gatekeeper、无头控制合流 |

> 08 规格书与本仓目录契约优先于 01~07 中的早期描述；01~07 保留为历史设计记录。

---

## 仓库结构（摘要）

```text
harness-sandbox/
├── cmd/{harness-supervisor,harness-control,harness-inner-bwrap}/   可执行入口（只装配）
├── pkg/sdk/{supervisorv1,controlv1,meshv1}/                        对外北向线协议契约
├── internal/
│   ├── pkg/{secret,lifecycle,clock,ids,metrics}/                   共享叶子包
│   ├── innerbwrap/                                                 内层遮蔽纯函数
│   ├── supervisor/{config,probe,sandbox,slot,procs,resources,proxy,api,storage,metrics,logredact}/
│   └── control/{config,auth,lease,mesh,ice,grant,signal,scheduler,wake,autoscale,webhook,api,compat,persist}/
├── packages/harness-mesh/                                          L1 开源 DSH 插件套件（9 包 + 打包器）
├── runtime/{base,serve,overlay}/                                   /opt/harness 运行时资产规范
├── deploy/{helm/harness-sandbox,docker,k8s}/                       部署（Helm + KEDA / Docker Compose）
├── scripts/verify-fullstack-e2e.mjs                                三层全栈跨语言 E2E 联调套件
├── .github/workflows/ci.yml                                        GitHub Actions 开源 CI 门禁
├── api/openapi/  artifacts/  test/                                 OpenAPI 3.1、制品锁、契约与攻防测试
└── docs/architecture/                                              架构宪章与规格书
```

完整目录树、每个包的职责与依赖红线见 [ARCHITECTURE_DIRECTORY.md](ARCHITECTURE_DIRECTORY.md)。
