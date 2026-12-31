// Package autoscale computes KEDA watermark metrics from supervisor
// capacities and writes pod-deletion-cost annotations
// (docs/architecture/08 §5.6). KEDA integration uses the metrics-api scaler
// (HTTP JSON at /v1/scaler/metrics) — no gRPC dependency. Kubernetes writes use
// the in-cluster REST API with the ServiceAccount token (standard library only).
// Layer L3.
//
// Allowed deps: pkg/sdk/**, internal/pkg/**. It reads capacities through its own
// Source port (implemented in cmd wiring by an adapter over scheduler).
package autoscale
