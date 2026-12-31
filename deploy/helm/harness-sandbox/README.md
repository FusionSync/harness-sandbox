# deploy/helm/harness-sandbox — Helm Chart 骨架（Stage 4B）

> 状态：`Chart.yaml` + `values.yaml`（**值契约已冻结**）+ 模板清单。模板文件由开发模型在 Stage 3B/4B 产出。

## 组件

| 组件 | 工作负载 | 默认 | 说明 |
|---|---|---|---|
| `control` | Deployment（≥ 2 副本，无状态） | 开 | `harness-control`；Service `:8080`；KEDA metrics-api 端点 `/v1/scaler/metrics` |
| `supervisor` | Deployment（多槽 Pod，SharedPool） | 开 | `harness-supervisor` PID 1；headless Service 供 control 发现 Pod |
| `agentSandbox` | 由 control 按需创建（L2 独享） | 关 | 1 Pod = 1 槽 |
| `relay` | Deployment | 关 | libp2p circuit-relay-v2 节点 |
| `coturn` | Deployment / hostNetwork | 关 | `use-auth-secret`，与 `harness-control` 共享 TURN secret |
| `keda` | ScaledObject（metrics-api trigger） | 开 | 依赖集群已装 KEDA |
| `storage` | RWX PVC（NFS / CephFS） | 开 | 存储根，挂到 supervisor `HARNESS_STORAGE_ROOT` |

## 计划模板清单（`templates/`）

```text
_helpers.tpl
control-deployment.yaml        control-service.yaml        control-configmap.yaml
control-serviceaccount.yaml    control-role.yaml           # pods: get/list/patch（写 pod-deletion-cost 注解）
supervisor-deployment.yaml     supervisor-service-headless.yaml   supervisor-configmap.yaml
supervisor-pdb.yaml
keda-scaledobject.yaml
storage-pvc.yaml
relay-deployment.yaml          coturn-deployment.yaml
security-seccomp-configmap.yaml  security-apparmor-configmap.yaml   # L0 档 Localhost 配置文件
NOTES.txt
```

## 安全档（`supervisor.securityProfile`）

| 值 | securityContext |
|---|---|
| `L1`（默认） | `privileged: true`、`runAsUser: 1000`、`runAsGroup: 1000`、`runAsNonRoot: true`、`readOnlyRootFilesystem: true`、`allowPrivilegeEscalation`（特权下由运行时忽略） |
| `L0` | `hostUsers: false`、`procMount: Unmasked`、`seccompProfile: Localhost`、`appArmorProfile: Localhost`、`runAsUser: 1000`、`capabilities.drop: [ALL]`；要求 K8s ≥ 1.33、内核 ≥ 6.3、卷支持 idmap |

## 红线

- 不得出现 `runAsUser: 0`；不得使用 RWO PVC 承载沙箱存储（无法漂移）。
- 秘密全部来自 `existingSecret` 引用，`values.yaml` 不含任何默认密钥。
- 不得硬编码任何上游业务平台地址；AuthProvider 通过 `control.auth.*` 配置。

## 验收

- [ ] `helm lint` 通过；`helm template` 在 L0 / L1 两档下均产出合法清单
- [ ] kind 集群端到端：安装 → 创建 intent → 沙箱 Ready → 删除 Pod 后在新 Pod 恢复（零脑裂）→ 水位扩缩容
