package controlv1

import "context"

// Client is the northbound v2 client contract of harness-control.
type Client interface {
	Setup(ctx context.Context, username, password, displayName string) (AuthTokenResponse, error)
	Login(ctx context.Context, username, password string) (AuthTokenResponse, error)
	CreateInstance(ctx context.Context, req CreateInstanceRequest) (InstanceView, error)
	GetInstance(ctx context.Context, instanceID string) (InstanceView, error)
	ListInstances(ctx context.Context) ([]InstanceView, error)
	StartInstance(ctx context.Context, instanceID string) (InstanceView, error)
	SuspendInstance(ctx context.Context, instanceID string) (InstanceView, error)
	StopInstance(ctx context.Context, instanceID string) (InstanceView, error)
	DeleteInstance(ctx context.Context, instanceID string) error
	ListNodes(ctx context.Context) ([]NodeView, error)
	GetNode(ctx context.Context, nodeID string) (NodeView, error)
	ArchiveNode(ctx context.Context, nodeID string) (NodeView, error)
	TunnelBase(instanceID string) string
}

// WebhookVerifier verifies inbound signed webhook deliveries.
type WebhookVerifier interface {
	Verify(id, timestamp, signature string, body []byte) (WebhookEvent, error)
}
