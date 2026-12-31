# pkg/sdk — 对外标准北向客户端契约

`pkg/sdk` 是 harness-sandbox 唯一允许被外部 Go 代码 `import` 的目录，承载**线协议数据结构（DTO）+ 客户端接口签名**。服务端实现位于 `internal/`，客户端实现（`net/http`）由开发模型在同包 `client_http.go` 中补齐。

| 子包 | 服务方 | 典型调用方 | 路由前缀 | JSON 风格 |
|---|---|---|---|---|
| `supervisorv1` | `harness-supervisor` | `harness-control`（SharedPool 后端）、本地直调 | `/v1/sandboxes`、`/v1/capacity` | camelCase |
| `controlv1` | `harness-control` | 任意上游业务平台、运维工具 | `/v1/sandboxes`、`/v1/intents`、`/v1/nodes`、`/v1/tunnel` | camelCase |
| `meshv1` | `harness-control`（`internal/control/api` + `compat`） | `harness-mesh` 端侧插件（`ControlPlaneAdapter`） | `/v1/mesh/...` 与兼容前缀 | snake_case（与既有线协议逐字节一致） |

## 规则

1. `pkg/**` 禁止 import `internal/**`；只用标准库。
2. 字段只增不删；破坏性变更新建 `*v2` 子包。
3. 所有秘密字段（`accessToken` 等）在服务端只驻留内存，禁止日志输出；客户端实现不得在错误信息中回显请求体。
4. 每个 DTO 变更须同步 `api/openapi/*.yaml`（Stage 2B/3A 产出）。

## 验收（交给开发/测试模型）

- `supervisorv1`：Stage 2B 完成 `client_http.go` + 与 `internal/supervisor/api` 的契约测试（httptest 往返）。
- `controlv1` / `meshv1`：Stage 3A 完成客户端 + 影子流量逐字段比对夹具（`test/fixtures/mesh/`）。
