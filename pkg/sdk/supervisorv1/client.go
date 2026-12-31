package supervisorv1

import (
	"context"
	"encoding/json"
)

// Client is the northbound client contract of harness-supervisor.
// The net/http implementation (client_http.go) is delivered in Stage 2B.
type Client interface {
	// Ensure is idempotent on (SandboxID, Generation): returns the existing slot
	// (waking it if needed) or allocates and starts a new one.
	Ensure(ctx context.Context, req EnsureRequest) (EnsureResponse, error)
	// Get returns the current status of a sandbox.
	Get(ctx context.Context, sandboxID string) (SandboxStatus, error)
	// Drain gracefully drains a sandbox (waits for the current turn, bounded by the deadline).
	Drain(ctx context.Context, sandboxID string, req DrainRequest) error
	// Revoke cuts all connections and kills the process tree in < 2s when force is true.
	Revoke(ctx context.Context, sandboxID string, force bool) error
	// Control forwards a whitelisted action to the slot's supervisor control channel.
	Control(ctx context.Context, sandboxID string, action ControlAction, body json.RawMessage) (json.RawMessage, error)
	// Capacity reports slot capacity and watermarks of this supervisor.
	Capacity(ctx context.Context) (Capacity, error)
	// ProxyBase returns the absolute data-plane base URL of a sandbox.
	ProxyBase(sandboxID string) string
}
