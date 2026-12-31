package controlv1

import (
	"encoding/json"
	"time"

	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

// Canonical v2 clean business REST routes served by harness-control (7 groups + health).
const (
	RouteHealthz = "/healthz"
	RouteReadyz  = "/readyz"

	// 1. Auth
	RouteAuthSetupStatus = "/v1/auth/setup-status"
	RouteAuthSetup       = "/v1/auth/setup"
	RouteAuthLogin       = "/v1/auth/login"
	RouteAuthMe          = "/v1/auth/me"
	RouteAuthPassword    = "/v1/auth/password"

	// 2. Users
	RouteUsers             = "/v1/users"
	RouteUser              = "/v1/users/{id}"
	RouteUserResetPassword = "/v1/users/{id}/reset-password"
	RouteUsersExternal     = "/v1/users/external"

	// 3. Nodes, Pairing & Signaling
	RouteNodes        = "/v1/nodes"
	RouteNode         = "/v1/nodes/{id}"
	RouteNodeArchive  = "/v1/nodes/{id}/archive"
	RoutePairStart    = "/v1/pair/start"
	RoutePairExchange = "/v1/pair/exchange"
	RouteSignalWS     = "/v1/signal/ws"

	// 4. Relays
	RouteRelays = "/v1/relays"
	RouteRelay  = "/v1/relays/{id}"

	// 5. Connections
	RouteConnections       = "/v1/connections"
	RouteConnectionsReport = "/v1/connections/report"

	// 6. Instances & Hosts
	RouteInstances       = "/v1/instances"
	RouteInstance        = "/v1/instances/{id}"
	RouteInstanceStart   = "/v1/instances/{id}/start"
	RouteInstanceSuspend = "/v1/instances/{id}/suspend"
	RouteInstanceStop    = "/v1/instances/{id}/stop"
	RouteInstanceProxy   = "/v1/instances/{id}/proxy/{path}"
	RouteHosts           = "/v1/hosts"
	RouteHostsRegister   = "/v1/hosts/register"
	RouteHostsHeartbeat  = "/v1/hosts/heartbeat"

	// 7. Policies
	RoutePolicies           = "/v1/policies"
	RoutePolicy             = "/v1/policies/{id}"
	RoutePolicyCapabilities = "/v1/policy/capabilities"
	RoutePolicyTicket       = "/v1/policy/ticket"
)

// Error is the JSON error body of every non-2xx response.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// UserView represents a user record returned by /v1/auth/* and /v1/users/*.
type UserView struct {
	ID           string          `json:"id"`
	AuthProvider string          `json:"authProvider"`
	AuthSubject  string          `json:"authSubject"`
	Username     *string         `json:"username,omitempty"`
	PlatformRole string          `json:"platformRole"`
	DisplayName  string          `json:"displayName"`
	Status       string          `json:"status"`
	Extra        json.RawMessage `json:"extra,omitempty"`
	CreatedAt    time.Time       `json:"createdAt"`
	UpdatedAt    time.Time       `json:"updatedAt"`
}

// AuthTokenResponse is returned by /v1/auth/setup and /v1/auth/login.
type AuthTokenResponse struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
	User      UserView  `json:"user"`
}

// NodeView is the northbound view of a DeviceNet node.
type NodeView struct {
	ID           string         `json:"id"`
	DeviceNetID  string         `json:"deviceNetId"`
	PublicKey    string         `json:"publicKey"`
	OwnerID      string         `json:"ownerId"`
	DisplayName  string         `json:"displayName"`
	Capabilities []string       `json:"capabilities"`
	Status       string         `json:"status"`
	Presence     string         `json:"presence"`
	BootID       string         `json:"bootId,omitempty"`
	Endpoints    []string       `json:"endpoints,omitempty"`
	LastSeenAt   *time.Time     `json:"lastSeenAt,omitempty"`
	Extra        map[string]any `json:"extra,omitempty"`
	CreatedAt    time.Time      `json:"createdAt"`
	UpdatedAt    time.Time      `json:"updatedAt"`
}

// RelayView represents a relay_endpoints entry.
type RelayView struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Kind          string         `json:"kind"`
	Endpoint      string         `json:"endpoint"`
	Region        string         `json:"region"`
	HasAuthConfig bool           `json:"hasAuthConfig"`
	Weight        int            `json:"weight"`
	Enabled       bool           `json:"enabled"`
	Extra         map[string]any `json:"extra,omitempty"`
	CreatedAt     time.Time      `json:"createdAt"`
	UpdatedAt     time.Time      `json:"updatedAt"`
}

// ConnectionRecordView represents a real connection_records audit row.
type ConnectionRecordView struct {
	ID            string     `json:"id"`
	StartedAt     time.Time  `json:"startedAt"`
	ConnectionID  string     `json:"connectionId"`
	SrcNodeID     string     `json:"srcNodeId"`
	SrcOwnerID    string     `json:"srcOwnerId"`
	DstNodeID     string     `json:"dstNodeId"`
	DstOwnerID    string     `json:"dstOwnerId"`
	Capability    string     `json:"capability"`
	PathKind      string     `json:"pathKind"`
	RelayEndpoint string     `json:"relayEndpoint"`
	RTTMs         *int       `json:"rttMs,omitempty"`
	Status        string     `json:"status"`
	CloseReason   string     `json:"closeReason"`
	EndedAt       *time.Time `json:"endedAt,omitempty"`
}

// InstanceLimits defines technical CPU/memory/PIDs caps for an instance.
type InstanceLimits struct {
	CPUMilli  int `json:"cpu_milli"`
	MemoryMiB int `json:"memory_mib"`
	PIDs      int `json:"pids"`
}

// InstanceMount defines one neutral storage mount for an instance.
type InstanceMount struct {
	Name     string `json:"name"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"read_only"`
}

// InstanceSpec holds the 3 pure technical parameters in instances.spec.
type InstanceSpec struct {
	Limits             InstanceLimits  `json:"limits"`
	Mounts             []InstanceMount `json:"mounts"`
	IdleSuspendSeconds int             `json:"idle_suspend_seconds"`
}

// CreateInstanceRequest is the body of POST /v1/instances.
type CreateInstanceRequest struct {
	OwnerID      string         `json:"ownerId,omitempty"`
	NodeID       string         `json:"nodeId,omitempty"`
	Provider     string         `json:"provider,omitempty"`
	DesiredState string         `json:"desiredState,omitempty"`
	Spec         InstanceSpec   `json:"spec,omitempty"`
	Extra        map[string]any `json:"extra,omitempty"`
	StartNow     bool           `json:"startNow,omitempty"`
}

// InstanceView represents an instances record.
type InstanceView struct {
	ID           string         `json:"id"`
	OwnerID      string         `json:"ownerId"`
	NodeID       *string        `json:"nodeId,omitempty"`
	Provider     string         `json:"provider"`
	ProviderRef  string         `json:"providerRef"`
	DesiredState string         `json:"desiredState"`
	Phase        string         `json:"phase"`
	LeaseEpoch   int64          `json:"leaseEpoch"`
	Spec         InstanceSpec   `json:"spec"`
	TunnelBase   string         `json:"tunnelBase"`
	Extra        map[string]any `json:"extra,omitempty"`
	CreatedAt    time.Time      `json:"createdAt"`
	UpdatedAt    time.Time      `json:"updatedAt"`
}

// HostView represents a registered fixed-container supervisor host.
type HostView struct {
	HostID        string                `json:"hostId"`
	BaseURL       string                `json:"baseUrl"`
	Provider      string                `json:"provider"`
	Draining      bool                  `json:"draining"`
	Capacity      supervisorv1.Capacity `json:"capacity"`
	MemoryUsedMiB int64                 `json:"memoryUsedMib,omitempty"`
	MemoryCapMiB  int64                 `json:"memoryCapMib,omitempty"`
	LastHeartbeat time.Time             `json:"lastHeartbeat"`
}

// PolicyRuleView represents a policy_rules record.
type PolicyRuleView struct {
	ID           string          `json:"id"`
	Source       string          `json:"source"`
	Domain       string          `json:"domain"`
	SubjectType  string          `json:"subjectType"`
	SubjectID    string          `json:"subjectId"`
	ResourceType string          `json:"resourceType"`
	ResourceID   string          `json:"resourceId"`
	Action       string          `json:"action"`
	Effect       string          `json:"effect"`
	Conditions   json.RawMessage `json:"conditions"`
	ExpiresAt    *time.Time      `json:"expiresAt,omitempty"`
	Extra        json.RawMessage `json:"extra,omitempty"`
	CreatedAt    time.Time       `json:"createdAt"`
	UpdatedAt    time.Time       `json:"updatedAt"`
}

// WebhookEventType / headers kept as neutral SDK constants for optional receivers.
type WebhookEventType string

const (
	EventNodeOnline          WebhookEventType = "node.online"
	EventNodeOffline         WebhookEventType = "node.offline"
	EventSandboxStateChanged WebhookEventType = "sandbox.state_changed"
	EventSandboxWakeFailed   WebhookEventType = "sandbox.wake_failed"
)

const (
	HeaderWebhookID        = "X-Harness-Webhook-Id"
	HeaderWebhookTimestamp = "X-Harness-Webhook-Timestamp"
	HeaderWebhookSignature = "X-Harness-Webhook-Signature"
)

type WebhookEvent struct {
	ID         string           `json:"id"`
	Type       WebhookEventType `json:"type"`
	OccurredAt time.Time        `json:"occurredAt"`
	Subject    string           `json:"subject"`
	Data       json.RawMessage  `json:"data,omitempty"`
}
