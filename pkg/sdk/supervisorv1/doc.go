// Package supervisorv1 defines the harness-supervisor northbound HTTP API
// contract (docs/architecture/08 §4.3).
//
// Authentication: in-cluster mTLS (preferred) or `Authorization: Bearer <SUPERVISOR_API_KEY>`.
// Idempotency: every mutating call is keyed by SandboxID (+ Generation for ensure).
// Secrets: EnsureRequest.Auth is kept in supervisor memory only and injected into
// the slot through the supervisor control channel; never logged, never persisted.
package supervisorv1
