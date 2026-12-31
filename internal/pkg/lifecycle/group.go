package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

const defaultStopTimeout = 15 * time.Second

// GroupOption configures a Runner.
type GroupOption func(*Runner)

// WithStopTimeout overrides the per-shutdown stop timeout.
func WithStopTimeout(d time.Duration) GroupOption {
	return func(r *Runner) {
		if d > 0 {
			r.stopTimeout = d
		}
	}
}

// Runner implements Group and Health.
type Runner struct {
	mu          sync.Mutex
	components  []Component
	stopTimeout time.Duration
}

// NewGroup creates a lifecycle Group that starts components in registration
// order and stops them in reverse order.
func NewGroup(opts ...GroupOption) *Runner {
	r := &Runner{
		stopTimeout: defaultStopTimeout,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// Add appends a component to the group.
func (r *Runner) Add(c Component) {
	if c == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.components = append(r.components, c)
}

// Run starts all components in order, waits for ctx cancellation, then stops
// all started components in reverse order.
func (r *Runner) Run(ctx context.Context) error {
	r.mu.Lock()
	comps := make([]Component, len(r.components))
	copy(comps, r.components)
	stopTimeout := r.stopTimeout
	r.mu.Unlock()

	started := make([]Component, 0, len(comps))
	for _, c := range comps {
		if err := c.Start(ctx); err != nil {
			stopErr := stopReverse(started, stopTimeout)
			return errors.Join(fmt.Errorf("lifecycle: start %s: %w", c.Name(), err), stopErr)
		}
		started = append(started, c)
	}

	<-ctx.Done()
	return stopReverse(started, stopTimeout)
}

// Live aggregates Health.Live across all registered components that implement Health.
func (r *Runner) Live(ctx context.Context) error {
	r.mu.Lock()
	comps := make([]Component, len(r.components))
	copy(comps, r.components)
	r.mu.Unlock()

	var errs []error
	for _, c := range comps {
		if h, ok := c.(Health); ok {
			if err := h.Live(ctx); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", c.Name(), err))
			}
		}
	}
	return errors.Join(errs...)
}

// Ready aggregates Health.Ready across all registered components that implement Health.
func (r *Runner) Ready(ctx context.Context) error {
	r.mu.Lock()
	comps := make([]Component, len(r.components))
	copy(comps, r.components)
	r.mu.Unlock()

	var errs []error
	for _, c := range comps {
		if h, ok := c.(Health); ok {
			if err := h.Ready(ctx); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", c.Name(), err))
			}
		}
	}
	return errors.Join(errs...)
}

func stopReverse(started []Component, timeout time.Duration) error {
	if len(started) == 0 {
		return nil
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var errs []error
	for i := len(started) - 1; i >= 0; i-- {
		c := started[i]
		if err := c.Stop(stopCtx); err != nil {
			errs = append(errs, fmt.Errorf("lifecycle: stop %s: %w", c.Name(), err))
		}
	}
	return errors.Join(errs...)
}
