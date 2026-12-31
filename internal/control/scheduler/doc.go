// Package scheduler reconciles sandbox intents with observed state and places
// sandboxes onto runtime backends (docs/architecture/08 §5.5): bin-packing over
// supervisor capacities, SharedPool backend through pkg/sdk/supervisorv1.Client,
// AgentSandbox backend (one slot per Pod), and dual-lock drift (lease epoch
// passed in EnsureRequest; storage lock enforced by the supervisor). Layer L3.
//
// Allowed deps: lease, mesh (sandbox-kind node presence updates), pkg/sdk/**, internal/pkg/**.
// Forbidden: internal/supervisor/**, signal, wake, api, compat, persist.
package scheduler
