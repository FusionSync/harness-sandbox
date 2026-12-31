# deploy/k8s — 节点级安全配置与原始清单

> 状态：目录预留；由开发模型在 Stage 3B/4B 产出。Helm Chart 会引用这里的文件。

| 计划路径 | 用途 |
|---|---|
| `security/seccomp/harness-bwrap.json` | L0 档 Localhost seccomp：RuntimeDefault + 放行 `unshare`、`clone(CLONE_NEWUSER…)`、`mount`、`umount2`、`pivot_root`、`setns` |
| `security/apparmor/harness-bwrap` | L0 档 AppArmor：在默认策略基础上允许 `userns,`、`mount,`（Ubuntu 24.04 `apparmor_restrict_unprivileged_userns=1` 节点必需） |
| `node/sysctl.md` | 节点调优：`fs.inotify.max_user_instances`、`user.max_user_namespaces`、`kubelet podPidsLimit` |
| `examples/` | 不使用 Helm 时的最小原始清单（supervisor Deployment L1 档 + headless Service） |

红线：不得提供 `runAsUser: 0` 示例；L0 档文件必须注明 K8s ≥ 1.33、内核 ≥ 6.3、卷需支持 idmap。
