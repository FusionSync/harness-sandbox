# test — 跨包测试布局（交给测试模型）

> 状态：目录预留，尚无任何测试。包内单元测试与 golden 文件放在各包自身目录（`*_test.go`、`testdata/`）；本目录只放跨进程 / 跨包测试。

| 计划路径 | 内容 | 批次 |
|---|---|---|
| `test/contract/` | `pkg/sdk/*` 客户端 ↔ `internal/*/api` 服务端 httptest 往返契约测试 | 2B / 3A |
| `test/fixtures/mesh/` | `meshv1` 影子流量录制样本（脱敏），compat 逐字节比对 | 3A |
| `test/attack/` | 2B 攻防用例：邻居 UDS 扫描、读邻居路径、kill 邻居、fork 炸弹、内存炸弹、撤权 < 2s、`kill -9` supervisor 后无孤儿、读 `/proc/1/environ` 无 token、读 `.credentials.yaml` 失败 | 2A / 2B |
| `test/e2e/` | docker compose（2C）与 kind（3B/4B）端到端：唤醒 1.5s、漂移零脑裂、水位扩缩容 | 2C / 3C / 4B |

规则：

- 测试只依赖标准库（`testing`、`net/http/httptest`）；需要 root / 特权容器的用例必须加构建标签 `//go:build attack` 或 `e2e`，默认 `go test ./...` 不运行。
- 夹具中不得出现真实 token、真实用户标识或任何私有平台名。
