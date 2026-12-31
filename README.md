# harness-sandbox

**可独立开源的 DSH 全家桶中间件：DeviceNet 设备互联控制面与中继 + 多实例 Sandbox 楼管 + K8s 自动弹性扩缩容 + 四层乐高开源 DSH 插件套件**

`harness-sandbox` 以 **Go（仅标准库）** 编写服务端、以 **TypeScript** 编写端侧 DSH 插件，遵循「与任何私有业务平台 100% 零耦合」的开源标准：任何人只需原版 `@deepseek-ai/dsh` + 本仓组件，即可搭建自己的设备互联网络与多租户云沙箱服务；企业业务能力只能以外部「叠加包」形式按开放协议挂载。

| 能力 | 组件 | 说明 |
|---|---|---|
| **DeviceNet 设备互联控制面与中继** | `harness-control`（mesh / signal / ice / grant）+ circuit-relay-v2 / coturn 配置 | 四类节点（desktop / byo_server / cloud_sandbox / agent_sandbox）统一为 `MeshNode`；challenge 签名注册、信令、TURN REST 凭据、Relay 下发；兼容既有线协议 |
| **多实例 Sandbox 楼管** | `harness-supervisor`（每 Pod PID 1）+ `harness-inner-bwrap` + `bootstrap.mjs` | 单容器多槽：外层 bwrap（user/pid/ipc/uts/mnt ns）、内层 DSH 沙箱遮蔽主密钥、Gatekeeper UDS 唯一入口、fd3 内存交付密钥、零误杀休眠、撤权 < 2s |
| **K8s 自动弹性扩缩容** | `harness-control`（scheduler / lease / wake / autoscale）+ Helm Chart | Bin-Packing 调度、租约 epoch + 存储锁双锁漂移零脑裂、信令拦截 1.5s 点击唤醒、KEDA 水位扩缩容与 pod-deletion-cost |
| **四层乐高开源 DSH 插件套件** | `packages/harness-mesh/*` | L0 原版 DSH → **L1 harness-mesh（开源）** → L2 企业叠加包（外部）→ L3 桌面壳 / 云镜像 |

> 当前阶段：**架构定稿 + 目录与接口契约骨架**。所有包只含 `doc.go` / 类型 / 接口签名，具体实现按 [ARCHITECTURE_DIRECTORY.md](ARCHITECTURE_DIRECTORY.md) 的批次清单推进。

---

## 文档导航

| 文档 | 内容 |
|---|---|
| [**ARCHITECTURE_DIRECTORY.md**](ARCHITECTURE_DIRECTORY.md) | **权威施工地图**：全仓目录树、模块职责与输入输出契约、依赖红线、Stage 2~4 分批开发与测试验收清单 |
| [08 - Stage 2 楼管与全家桶开源中间件定稿规格书](docs/architecture/08-stage2-supervisor-and-fullstack-oss-spec.md) | 内核隔离实测与外层/内层 profile、UDS 拓扑、overlay 协议、Supervisor 工程规格、Mesh 控制面 + 调度 + 扩缩容、插件分层 |
| [01 - 终态统一节点模型、三种启动方案与开源三层解耦](docs/architecture/01-system-overview.md) | 总体模型 |
| [02 - 通信与连接协议终态](docs/architecture/02-protocol-and-channels.md) | DeviceNet 选路 + 三通道断线重放 + 原生透传 |
| [03 - 单容器多实例安全隔离与 Go PID-1 Supervisor](docs/architecture/03-multi-instance-isolation.md) | 隔离设计（per-slot `RLIMIT_NPROC` 已由 08 规格 T4 废止） |
| [04 - 存储规范与 UserNS 零 chown 漂移](docs/architecture/04-cloud-drive-storage.md) | 零 SQLite 进 NFS、个人云盘、防脑裂 |
| [05 - K8s 双轨弹性扩缩容与点击即唤醒](docs/architecture/05-autoscaling-and-lifecycle.md) | 扩缩容与生命周期 |
| [06 - 接口契约总表与演进路线图](docs/architecture/06-roadmap-and-contracts.md) | Phase 1~4 路线 |
| [07 - Stage 1 施工级规格书](docs/architecture/07-stage1-v2-protocol-and-agent-convergence-spec.md) | v2 帧协议、Gatekeeper、无头控制合流 |

> 08 规格书与本仓新目录契约优先于 01~07 中的早期描述；01~07 保留为历史设计记录。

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
├── packages/harness-mesh/                                          L1 开源 DSH 插件套件
├── runtime/{base,serve,overlay}/                                   /opt/harness 运行时资产规范
├── deploy/{helm/harness-sandbox,docker,k8s}/                       部署
├── api/openapi/  artifacts/  test/                                 规格、制品锁、测试布局
└── docs/architecture/                                              架构宪章与规格书
```

完整目录树、每个包的职责与依赖红线见 [ARCHITECTURE_DIRECTORY.md](ARCHITECTURE_DIRECTORY.md)。

## 研发分工

- 架构设计（目录、契约、规格书）：Claude Opus 5.5。
- 具体开发、测试、调试：Gemini Carbon / Gemini Neon，按施工地图在既有包内补齐实现；契约变更须走架构评审。

## 构建

```sh
go vet ./...
go build ./...
```

当前骨架只依赖 Go 1.23 标准库；三个入口在实现前均以非 0 退出码提示「skeleton only」。
