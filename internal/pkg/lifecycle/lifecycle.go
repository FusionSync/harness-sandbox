// Package lifecycle defines the start/stop contract shared by every long-running
// component of harness-supervisor and harness-control.
package lifecycle

import "context"

// Component is a long-running unit started and stopped in dependency order by cmd/*.
type Component interface {
	// Name is a stable, log-friendly identifier.
	Name() string
	// Start must return once the component is serving (or fail fast).
	Start(ctx context.Context) error
	// Stop must release all resources before ctx is done.
	Stop(ctx context.Context) error
}

// Health is implemented by components that participate in /healthz or /readyz.
type Health interface {
	// Live reports process-level health (/healthz).
	Live(ctx context.Context) error
	// Ready reports whether the component accepts new work (/readyz).
	Ready(ctx context.Context) error
}

// Group starts components in order and stops them in reverse order.
type Group interface {
	Add(c Component)
	Run(ctx context.Context) error
}
