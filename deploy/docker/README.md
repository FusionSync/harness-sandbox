# deploy/docker — 本地单机多实例编排

> 状态：目录预留；由开发模型在 Stage 2B/2C 产出。

计划内容：

| 文件 | 用途 |
|---|---|
| `compose.yaml` | 本机模拟 **L1 档**：`privileged: true` + `user: "1000:1000"` + `read_only: true` + tmpfs `/tmp`、`/run`；挂载本地目录作为存储根；可选挂载 overlay 只读目录 |
| `compose.control.yaml` | 叠加 `harness-control`（`persist.kind=memory`）+ 可选 coturn，用于 Stage 3 本地联调 |
| `README` 段落 | 2B 攻防验收脚本的运行方式（脚本放在 `test/attack/`） |

红线：不得以 root 运行 supervisor；不得把宿主 `/proc` 或 docker.sock 挂入容器。
