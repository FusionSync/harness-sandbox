# test — Cross-Package Contract & Security Test Suites

Unit tests live alongside their respective packages (`*_test.go`). This directory hosts cross-component contract, packaging, OpenAPI alignment, and security attack tests:

| Path | Scope |
|---|---|
| `test/contract/supervisor_contract_test.go` | `pkg/sdk/supervisorv1` HTTP client <-> `internal/supervisor/api` round-trip contract |
| `test/contract/control_supervisor_contract_test.go` | `harness-control` v2 (Gin + GORM + goose + `gorilla/websocket`) <-> multi-`harness-supervisor` bin-packing, CAS epoch fencing, Click-to-Wake, and node archival |
| `test/contract/stage3b_packaging_contract_test.go` | Live Gin-to-OpenAPI 3.1 bijective route & DTO alignment, Dockerfile/Compose validation, Helm AST checks, and full-repo open-source sanitization gate |
| `test/attack/stage2_attack_test.go` | Supervisor isolation & security attack tests (mount traversal, secret redaction, forced revocation) |

## Rules

- No real credentials, tokens, personal emails, or proprietary terms may appear in any test fixture.
- All suites must pass under `go test -race -count=1 ./...`.
