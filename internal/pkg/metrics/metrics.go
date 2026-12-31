// Package metrics defines a dependency-free metrics registry port. The
// implementation (Stage 2B) writes the Prometheus text exposition format
// directly; no Prometheus client library is allowed (standard library only).
package metrics

import "net/http"

// Labels are metric label pairs. Label cardinality MUST stay bounded
// (slot index, state, level — never sandboxId, userId or tokens).
type Labels map[string]string

// Counter is a monotonically increasing value.
type Counter interface {
	Add(delta float64, l Labels)
}

// Gauge is a value that can go up and down.
type Gauge interface {
	Set(v float64, l Labels)
}

// Histogram observes distributions (e.g. start / revoke durations).
type Histogram interface {
	Observe(v float64, l Labels)
}

// Registry creates metrics and serves them over HTTP.
type Registry interface {
	http.Handler
	Counter(name, help string) Counter
	Gauge(name, help string) Gauge
	Histogram(name, help string, buckets []float64) Histogram
}
