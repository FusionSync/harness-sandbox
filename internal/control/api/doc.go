// Package api serves the harness-control northbound HTTP surface:
// pkg/sdk/controlv1 routes (/v1/intents, /v1/sandboxes*, /v1/nodes*,
// /v1/grants*, /v1/principals*, /v1/supervisors*, /v1/scaler/metrics,
// /v1/autoscale/deletion-costs, /v1/metrics, health) and the
// pkg/sdk/meshv1 routes under /v1/mesh (whose handler is reused by compat).
// Layer L5.
//
// Allowed deps: every control domain package (through interfaces), pkg/sdk/**, internal/pkg/**.
// Forbidden: persist/** (adapters are wired by cmd only), internal/supervisor/**.
package api
