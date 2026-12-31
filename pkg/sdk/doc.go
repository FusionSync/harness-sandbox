// Package sdk is the root of the public, importable northbound contracts of
// harness-sandbox. Everything under pkg/sdk is a stable wire contract:
//
//   - supervisorv1: harness-supervisor northbound HTTP API (/v1/sandboxes, /v1/capacity).
//     Consumed by harness-control's SharedPool RuntimeBackend or by direct local callers.
//   - controlv1:    harness-control northbound HTTP API (/v1/sandboxes, /v1/intents,
//     /v1/nodes, /v1/grants) and signed webhook events. Consumed by any upstream platform.
//   - meshv1:       device-mesh wire protocol (snake_case) served under /v1/mesh and,
//     byte-for-byte identical, under legacy compat prefixes. Consumed by edge plugins.
//
// Rules (enforced in review and by `go vet`-level import checks in CI):
//   - pkg/** MUST NOT import internal/**.
//   - Standard library only.
//   - Breaking changes require a new major sub-package (supervisorv2, ...).
package sdk
