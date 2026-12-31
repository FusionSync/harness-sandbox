package controlv1

import (
	"encoding/json"
	"time"

	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

// Routes served by harness-control (northbound, camelCase JSON).
const (
	RouteIntents             = "/v1/intents"               // POST upsert business intent
	RouteSandboxes           = "/v1/sandboxes"             // GET list
	RouteSandbox             = "/v1/sandboxes/{id}"        // GET observed status
	RouteSandboxEnsure       = "/v1/sandboxes/{id}/ensure" // POST
	RouteSandboxSuspend      = "/v1/sandboxes/{id}/suspend"
	RouteSandboxStop         = "/v1/sandboxes/{id}/stop"
	RouteSandboxRevoke       = "/v1/sandboxes/{id}/revoke"
	RouteNodes               = "/v1/nodes"                                // GET MeshNode list (scoped to principal)
	RouteNodesBatchStatus    = "/v1/nodes/batch-status"                   // POST batch runtime status by nodeIds/externalIds
	RouteNode                = "/v1/nodes/{nodeId}"                       // GET / DELETE
	RouteNodeByExternal      = "/v1/nodes/by-external/{externalId}"       // GET / DELETE
	RouteNodeBan             = "/v1/nodes/{nodeId}/ban"                   // POST
	RouteNodeUnban           = "/v1/nodes/{nodeId}/unban"                 // POST
	RouteNodeByExternalBan   = "/v1/nodes/by-external/{externalId}/ban"   // POST
	RouteNodeByExternalUnban = "/v1/nodes/by-external/{externalId}/unban" // POST
	RouteGrantsByRef         = "/v1/grants/by-ref/{externalRef}"          // PUT / DELETE idempotent L2 binding
	RoutePrincipalRevoke     = "/v1/principals/{userId}/revoke"           // POST sub-2s Kill Switch
	RouteScalerMetrics       = "/v1/scaler/metrics"                       // GET KEDA metrics-api payload
	RouteMetrics             = "/v1/metrics"                              // GET Prometheus
	RouteHealthz             = "/healthz"
	RouteReadyz              = "/readyz"
)

// DesiredState is the business intent of a sandbox.
type DesiredState string

const (
	DesiredActive  DesiredState = "Active"
	DesiredStopped DesiredState = "Stopped"
	DesiredRevoked DesiredState = "Revoked"
)

// Pool selects the runtime backend.
type Pool string

const (
	PoolShared       Pool = "shared"        // multi-slot Pods managed by harness-supervisor
	PoolAgentSandbox Pool = "agent-sandbox" // one slot per Pod (L2)
)

// NodeKind is the kind of a MeshNode.
type NodeKind string

const (
	NodeDesktop      NodeKind = "desktop"
	NodeBYOServer    NodeKind = "byo_server"
	NodeCloudSandbox NodeKind = "cloud_sandbox"
	NodeAgentSandbox NodeKind = "agent_sandbox"
)

// Presence is the online presence of a MeshNode.
type Presence string

const (
	PresenceOnline    Presence = "online"
	PresenceOffline   Presence = "offline"
	PresenceSuspended Presence = "suspended" // still listed, standby badge
	PresenceWaking    Presence = "waking"
)

// Owner identifies the owning principal.
type Owner struct {
	TenantID string `json:"tenantId"`
	UserID   string `json:"userId"`
}

// SandboxIntent is the body of POST /v1/intents (idempotent upsert by SandboxID).
type SandboxIntent struct {
	SandboxID     string                   `json:"sandboxId"`
	ExternalID    string                   `json:"externalId,omitempty"`
	NodeID        string                   `json:"nodeId,omitempty"`
	Owner         Owner                    `json:"owner"`
	Mode          supervisorv1.Mode        `json:"mode"`
	Desired       DesiredState             `json:"desired"`
	Pool          Pool                     `json:"pool"`
	Limits        supervisorv1.Limits      `json:"limits"`
	Network       supervisorv1.NetworkMode `json:"network,omitempty"`
	Idle          supervisorv1.IdlePolicy  `json:"idle,omitempty"`
	PluginContext json.RawMessage          `json:"pluginContext,omitempty"` // opaque
	Labels        map[string]string        `json:"labels,omitempty"`
}

// SandboxView is the observed state of a sandbox.
type SandboxView struct {
	SandboxID  string                 `json:"sandboxId"`
	Owner      Owner                  `json:"owner"`
	Desired    DesiredState           `json:"desired"`
	Observed   supervisorv1.SlotState `json:"observed"`
	Generation int64                  `json:"generation"`
	LeaseEpoch int64                  `json:"leaseEpoch"`
	Pod        string                 `json:"pod,omitempty"`
	Slot       int                    `json:"slot,omitempty"`
	NodeID     string                 `json:"nodeId,omitempty"`
	TunnelBase string                 `json:"tunnelBase,omitempty"`
	UpdatedAt  time.Time              `json:"updatedAt"`
}

// SandboxRef links a sandbox-kind MeshNode to its sandbox.
type SandboxRef struct {
	SandboxID string       `json:"sandboxId"`
	Pool      Pool         `json:"pool"`
	Intent    DesiredState `json:"intent"`
}

// NodeView is the northbound projection of a MeshNode.
type NodeView struct {
	NodeID            string            `json:"nodeId"`
	ExternalID        string            `json:"externalId,omitempty"`
	DeviceNetID       string            `json:"deviceNetId"`
	PublicKey         string            `json:"publicKey"`
	Kind              NodeKind          `json:"kind"`
	Owner             Owner             `json:"owner"`
	DisplayName       string            `json:"displayName,omitempty"`
	Hostname          string            `json:"hostname,omitempty"`
	Capabilities      []string          `json:"capabilities,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
	Endpoints         []string          `json:"endpoints,omitempty"`
	AllowRemoteAccess bool              `json:"allowRemoteAccess"`
	Banned            bool              `json:"banned,omitempty"`
	Presence          Presence          `json:"presence"`
	BootID            string            `json:"bootId,omitempty"`
	ConfigVersion     int64             `json:"configVersion"`
	LastSeenAt        time.Time         `json:"lastSeenAt"`
	LeaseExpiresAt    time.Time         `json:"leaseExpiresAt"`
	SandboxRef        *SandboxRef       `json:"sandboxRef,omitempty"`
}

// BatchNodeStatusRequest queries runtime status for multiple nodes by nodeIds and/or externalIds.
type BatchNodeStatusRequest struct {
	NodeIDs     []string `json:"nodeIds,omitempty"`
	ExternalIDs []string `json:"externalIds,omitempty"`
	TenantID    string   `json:"tenantId,omitempty"`
}

// BatchNodeStatusResponse returns matched nodes and any unresolved identifiers.
type BatchNodeStatusResponse struct {
	Nodes               []NodeView `json:"nodes"`
	NotFoundNodeIDs     []string   `json:"notFoundNodeIds,omitempty"`
	NotFoundExternalIDs []string   `json:"notFoundExternalIds,omitempty"`
}

// PrincipalRevokeRequest triggers the sub-2s principal Kill Switch.
type PrincipalRevokeRequest struct {
	TenantID      string `json:"tenantId,omitempty"`
	JTI           string `json:"jti,omitempty"`
	JTITTLSeconds int    `json:"jtiTtlSeconds,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

// PrincipalRevokeResponse reports immediate revocation effects.
type PrincipalRevokeResponse struct {
	OK                  bool      `json:"ok"`
	TenantID            string    `json:"tenantId"`
	UserID              string    `json:"userId"`
	RevokedBefore       time.Time `json:"revokedBefore"`
	DisconnectedSignals int       `json:"disconnectedSignals"`
	ClosedProxies       int       `json:"closedProxies"`
}

// WebhookEventType enumerates outbound webhook events.
type WebhookEventType string

const (
	EventNodeOnline          WebhookEventType = "node.online"
	EventNodeOffline         WebhookEventType = "node.offline"
	EventSandboxStateChanged WebhookEventType = "sandbox.state_changed"
	EventSandboxWakeFailed   WebhookEventType = "sandbox.wake_failed"
	EventMeteringUsage       WebhookEventType = "metering.usage"
)

// Webhook signing headers. Signature = hex(HMAC-SHA256(secret, timestamp + "." + body)).
const (
	HeaderWebhookID        = "X-Harness-Webhook-Id"
	HeaderWebhookTimestamp = "X-Harness-Webhook-Timestamp"
	HeaderWebhookSignature = "X-Harness-Webhook-Signature"
)

// WebhookEvent is the outbound webhook envelope.
type WebhookEvent struct {
	ID         string           `json:"id"`
	Type       WebhookEventType `json:"type"`
	OccurredAt time.Time        `json:"occurredAt"`
	Owner      Owner            `json:"owner"`
	Subject    string           `json:"subject"` // sandboxId or nodeId
	Data       json.RawMessage  `json:"data,omitempty"`
}

// ScalerMetrics is the KEDA metrics-api payload (valueLocation: "value").
type ScalerMetrics struct {
	Value          float64 `json:"value"`
	SlotsTotal     int     `json:"slotsTotal"`
	SlotsUsed      int     `json:"slotsUsed"`
	SlotsWarm      int     `json:"slotsWarm"`
	ActiveTurns    int     `json:"activeTurns"`
	DesiredReplica int     `json:"desiredReplicas"`
}

// Error is the JSON error body of every non-2xx response.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
