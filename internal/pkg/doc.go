// Package pkg is the root of shared leaf packages used by both
// internal/supervisor and internal/control.
//
// Red lines:
//   - internal/pkg/** imports ONLY the standard library (and other internal/pkg/** leaves).
//   - internal/pkg/** MUST NOT import internal/supervisor/**, internal/control/**,
//     internal/innerbwrap or pkg/sdk/** — it is the bottom layer.
//
// Sub-packages:
//
//	secret    Secret value type that never prints/serializes its content; token generator port
//	lifecycle Component / Health contracts and ordered start/stop
//	clock     injectable time source for deterministic tests
//	ids       typed identifiers shared by domain packages
//	metrics   dependency-free metrics registry port (Prometheus text exposition)
package pkg
