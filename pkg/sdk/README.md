# pkg/sdk — Public Northbound Go SDK Contracts

`pkg/sdk` is the only directory intended for import by external Go callers. It provides wire-protocol DTOs and `net/http` clients for `harness-supervisor`, `harness-control`, and the DeviceNet wire protocol.

| Subpackage | Target Server | Primary Callers | Route Prefix | JSON Style |
|---|---|---|---|---|
| `supervisorv1` | `harness-supervisor` | `harness-control` `sandbox_slot` provider, local tooling | `/v1/sandboxes`, `/v1/capacity` | camelCase |
| `controlv1` | `harness-control` | Upstream business platforms, ops CLIs | `/v1/auth`, `/v1/users`, `/v1/nodes`, `/v1/relays`, `/v1/connections`, `/v1/instances`, `/v1/hosts`, `/v1/policies` | camelCase |
| `meshv1` | `harness-control` | DeviceNet agents and `harness-mesh` plugins | `/v1/mesh/devicenet/*` and `/client/devicenet/*` | snake_case |

## Rules

1. `pkg/**` never imports `internal/**`.
2. Fields are additive-only within a major API version; breaking changes require a new `*v2` package.
3. Secret fields (`accessToken`, bearer tokens, etc.) stay in memory only and are never logged or echoed in error messages.
4. Every DTO change must stay aligned with `api/openapi/*.yaml` (enforced by contract tests).
