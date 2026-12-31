# api/openapi — Authoritative OpenAPI 3.1 Specifications

The Go contracts under `pkg/sdk/*` and route registrations under `internal/supervisor/api`, `internal/control/api`, and `internal/control/compat` are the source of truth. Contract tests in `test/contract/` continuously verify 100% route and schema alignment.

| Specification | Covered Implementation & Go SDK |
|---|---|
| [supervisor-v1.yaml](supervisor-v1.yaml) | `internal/supervisor/api` + `pkg/sdk/supervisorv1` |
| [control-v1.yaml](control-v1.yaml) | `internal/control/api` + `internal/control/compat` + `pkg/sdk/controlv1` + `pkg/sdk/meshv1` (both `/v1/mesh/*` and `/client/*` prefixes, plus signed webhooks) |
