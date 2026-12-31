// Package slot owns the slot state machine and orchestrates one slot's full
// lifecycle (docs/architecture/08 §4.2, §4.5): allocate → storage lock + mounts →
// outer argv → spawn with fd3 secret delivery → readiness over Gatekeeper UDS →
// idle judgement (four signals + 60s confirmation) → drain/stop/revoke (<2s).
// Layer L3.
//
// Allowed deps: config, probe, sandbox, procs, resources, storage, logredact,
// metrics, pkg/sdk/supervisorv1, internal/pkg/**.
// Forbidden: proxy, api (they depend on slot through the Manager/Target interfaces).
package slot
