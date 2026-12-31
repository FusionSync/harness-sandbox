# api/openapi — 北向 API 机器可读规格

> 状态：目录预留。Go 契约（`pkg/sdk/*`）是唯一事实来源；OpenAPI 文件由开发模型从 Go 契约生成或手写，并以契约测试保证一致。

| 计划文件 | 对应 Go 契约 | 批次 |
|---|---|---|
| `supervisor-v1.yaml` | `pkg/sdk/supervisorv1` | Stage 2B |
| `control-v1.yaml` | `pkg/sdk/controlv1` | Stage 3B |
| `mesh-v1.yaml` | `pkg/sdk/meshv1`（`/v1/mesh` 与兼容前缀共用） | Stage 3A |
