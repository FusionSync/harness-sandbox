// Package supervisor is the root of harness-supervisor internals (Stage 2B).
//
// Layering (lower layers MUST NOT import higher layers):
//
//	L4  api, proxy                     northbound HTTP surface
//	L3  slot                           slot state machine and orchestration
//	L2  probe, sandbox, procs,         capability detection, bwrap argv, process
//	    resources, storage             trees, cgroup/watchdog, mounts + lock file
//	L1  config, metrics, logredact     leaves
//	L0  internal/pkg/**, pkg/sdk/supervisorv1
//
// Red lines:
//   - MUST NOT import internal/control/** (talk to the control plane only via
//     pkg/sdk/supervisorv1 wire types, served by api).
//   - MUST NOT import internal/innerbwrap (separate binary, separate trust boundary).
//   - No upstream business-platform concepts: mode and pluginContext are opaque.
//   - Secrets are internal/pkg/secret.Secret end-to-end; never logged or persisted.
package supervisor
