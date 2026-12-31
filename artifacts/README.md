# artifacts — 运行时与叠加包拉取清单

> 状态：目录预留；由开发模型在 Stage 2A 产出。`artifacts/cache/` 与 `artifacts/downloads/` 已被 `.gitignore` 忽略。

| 计划文件 | 用途 |
|---|---|
| `runtime.lock.json` | 底座依赖锁：Node 版本 + sha256、`@deepseek-ai/dsh` 版本 + 完整性哈希、bubblewrap / passt 版本 |
| `overlays.lock.json` | 可选叠加包：OCI 引用或下载 URL + 整包 sha256 + `overlay-manifest.json` 摘要 |
| `verify.sh` | 下载到 `artifacts/downloads/` 并逐项校验 sha256；失败退出非 0 |

红线：只允许开源制品出现在本仓锁文件中；私有叠加包的锁文件属于其各自仓库。
