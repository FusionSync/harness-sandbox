package controlv1

import "context"

// ListOptions paginates list calls.
type ListOptions struct {
	Cursor string
	Limit  int
}

// Client is the northbound client contract of harness-control.
// The net/http implementation (client_http.go) is delivered in Stage 3B.
type Client interface {
	UpsertIntent(ctx context.Context, intent SandboxIntent) (SandboxView, error)
	GetSandbox(ctx context.Context, sandboxID string) (SandboxView, error)
	ListSandboxes(ctx context.Context, opts ListOptions) ([]SandboxView, string, error)
	Ensure(ctx context.Context, sandboxID string) (SandboxView, error)
	Suspend(ctx context.Context, sandboxID string) error
	Stop(ctx context.Context, sandboxID string) error
	Revoke(ctx context.Context, sandboxID string) error
	ListNodes(ctx context.Context, opts ListOptions) ([]NodeView, string, error)
	GetNode(ctx context.Context, nodeID string) (NodeView, error)
	TunnelBase(sandboxID string) string
}

// WebhookVerifier verifies inbound webhook deliveries on the receiver side.
type WebhookVerifier interface {
	Verify(id, timestamp, signature string, body []byte) (WebhookEvent, error)
}
