// Package wake implements Click-to-Wake by signal interception
// (docs/architecture/08 §5.4): when a signal targets a suspended sandbox node
// whose intent is Active, the envelope is held (TTL 30s), presence becomes
// waking, the caller gets {waking:true, retry_after_ms:1500}, the scheduler
// ensures the sandbox, and on mesh ReadyEvent with a NEW boot id the held
// envelopes are re-bound to that boot id and flushed. On failure the sender
// receives a close event with a reason code. Layer L4.
//
// Allowed deps: signal, mesh, scheduler, internal/pkg/**. Forbidden: api, compat, persist.
package wake
