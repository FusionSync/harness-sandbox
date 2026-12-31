// Package api serves the harness-supervisor northbound HTTP API defined in
// pkg/sdk/supervisorv1: /v1/sandboxes*, /v1/capacity, /v1/metrics, /healthz,
// /readyz. Layer L4 (top).
//
// Rules: authenticate every /v1 call (mTLS or bearer, constant-time compare);
// all mutating calls idempotent by sandboxId; never log request bodies (auth);
// /readyz returns 503 with probe reasons while draining or when isolation is
// insufficient for the requested mode.
//
// Allowed deps: slot, proxy, probe, metrics, config, pkg/sdk/supervisorv1, internal/pkg/**.
package api
