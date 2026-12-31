package meshv1

import (
	"encoding/json"
	"time"
)

// Path prefixes. See package doc.
const (
	PrefixV1     = "/v1/mesh"
	PrefixCompat = "/client"
)

// Sub-paths appended to a prefix (all POST).
const (
	PathChallenge       = "/devicenet/challenge"
	PathRegister        = "/devicenet/register"
	PathEndpoints       = "/devicenet/endpoints"
	PathReady           = "/devicenet/ready"
	PathToken           = "/devicenet/token"
	PathICEServers      = "/devicenet/ice_servers"
	PathDevices         = "/devicenet/devices"
	PathSignal          = "/devicenet/signal"
	PathClose           = "/devicenet/close"
	PathAuditReport     = "/devicenet/audit/report"
	PathTerminalDetail  = "/terminal/detail"
	PathTerminalUpdate  = "/terminal/update"
	PathReportRegister  = "/terminal/report/register"
	PathReportHeartbeat = "/terminal/report/heartbeat"
	PathReportClose     = "/terminal/report/close"
)

// ChallengeRequest asks for a nonce to prove possession of the device key.
type ChallengeRequest struct {
	TerminalID  string `json:"terminal_id"`
	DeviceNetID string `json:"device_net_id"`
	PublicKey   string `json:"public_key"`
}

// ChallengeResponse carries the nonce to be signed.
type ChallengeResponse struct {
	Nonce     string    `json:"nonce"`
	ExpiresAt time.Time `json:"expires_at"`
}

// RegisterRequest registers (or re-registers) a node with a signed nonce.
type RegisterRequest struct {
	TerminalID   string            `json:"terminal_id"`
	ExternalID   string            `json:"external_id,omitempty"`
	DeviceNetID  string            `json:"device_net_id"`
	PublicKey    string            `json:"public_key"`
	Nonce        string            `json:"nonce"`
	Signature    string            `json:"signature"`
	BootID       string            `json:"boot_id"`
	Kind         string            `json:"kind,omitempty"` // desktop | byo_server | cloud_sandbox | agent_sandbox
	DisplayName  string            `json:"display_name,omitempty"`
	Hostname     string            `json:"hostname,omitempty"`
	Capabilities []string          `json:"capabilities,omitempty"`
	Labels       map[string]string `json:"labels,omitempty"`
	Endpoints    []string          `json:"endpoints,omitempty"`
}

// ControlPlane is the realtime signaling channel credential.
type ControlPlane struct {
	WebsocketURL string    `json:"websocket_url"`
	Token        string    `json:"token"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// ICEServer is a STUN/TURN server entry (TURN REST credentials:
// username = "<unixExpiry>:<terminal_id>", credential = base64(HMAC-SHA1(secret, username))).
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

// RelayService is a libp2p circuit-relay-v2 service entry.
type RelayService struct {
	ID         string   `json:"id"`
	Multiaddrs []string `json:"multiaddrs"`
}

// RegisterResponse is returned by register.
type RegisterResponse struct {
	ControlPlane  ControlPlane   `json:"control_plane"`
	ICEServers    []ICEServer    `json:"ice_servers"`
	RelayURLs     []string       `json:"relay_urls"`
	RelayServices []RelayService `json:"relay_services"`
	ConfigVersion int64          `json:"config_version"`
}

// EndpointsRequest updates observed endpoints (multiaddrs).
type EndpointsRequest struct {
	TerminalID string   `json:"terminal_id"`
	BootID     string   `json:"boot_id"`
	Endpoints  []string `json:"endpoints"`
}

// ReadyRequest marks the node ready for inbound connections.
type ReadyRequest struct {
	TerminalID string `json:"terminal_id"`
	BootID     string `json:"boot_id"`
}

// TokenResponse refreshes the signaling channel credential.
type TokenResponse struct {
	ControlPlane ControlPlane `json:"control_plane"`
}

// ICEServersResponse returns fresh ICE servers.
type ICEServersResponse struct {
	ICEServers []ICEServer `json:"ice_servers"`
}

// Device is one entry of the device list.
type Device struct {
	TerminalID        string            `json:"terminal_id"`
	ExternalID        string            `json:"external_id,omitempty"`
	DeviceNetID       string            `json:"device_net_id"`
	Kind              string            `json:"kind"`
	DisplayName       string            `json:"display_name,omitempty"`
	Hostname          string            `json:"hostname,omitempty"`
	Capabilities      []string          `json:"capabilities,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
	Online            bool              `json:"online"`
	Presence          string            `json:"presence"` // online | offline | suspended | waking
	AllowRemoteAccess bool              `json:"allow_remote_access"`
	Banned            bool              `json:"banned,omitempty"`
	Endpoints         []string          `json:"endpoints,omitempty"`
}

// DevicesResponse lists devices visible to the caller.
type DevicesResponse struct {
	Devices []Device `json:"devices"`
}

// SignalRequest relays an opaque signaling payload to a target node.
type SignalRequest struct {
	FromTerminalID string          `json:"from_terminal_id"`
	ToTerminalID   string          `json:"to_terminal_id"`
	ToBootID       string          `json:"to_boot_id,omitempty"`
	Kind           string          `json:"kind"` // offer | answer | candidate | upgrade | ...
	Payload        json.RawMessage `json:"payload"`
	Signature      string          `json:"signature,omitempty"`
}

// SignalResponse: Waking/RetryAfterMs are set when the target is suspended
// and Click-to-Wake was triggered (HTTP 202 on PrefixV1; plain ok on PrefixCompat).
type SignalResponse struct {
	OK           bool  `json:"ok"`
	Waking       bool  `json:"waking,omitempty"`
	RetryAfterMs int64 `json:"retry_after_ms,omitempty"`
}

// CloseRequest closes a connection/session between nodes.
type CloseRequest struct {
	TerminalID string `json:"terminal_id"`
	PeerID     string `json:"peer_id,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// AuditReport reports a connection audit event.
type AuditReport struct {
	TerminalID string          `json:"terminal_id"`
	Event      string          `json:"event"`
	At         time.Time       `json:"at"`
	Detail     json.RawMessage `json:"detail,omitempty"`
}

// TerminalDetailRequest queries one terminal.
type TerminalDetailRequest struct {
	TerminalID string `json:"terminal_id"`
}

// TerminalUpdateRequest updates remote-access flag or display name.
type TerminalUpdateRequest struct {
	TerminalID        string  `json:"terminal_id"`
	AllowRemoteAccess *bool   `json:"allow_remote_access,omitempty"`
	DisplayName       *string `json:"display_name,omitempty"`
}

// ReportRegisterRequest registers a terminal for heartbeat reporting.
type ReportRegisterRequest struct {
	BootID   string          `json:"boot_id"`
	Hostname string          `json:"hostname,omitempty"`
	Platform string          `json:"platform,omitempty"`
	Version  string          `json:"version,omitempty"`
	Extra    json.RawMessage `json:"extra,omitempty"`
}

// ReportRegisterResponse returns the assigned terminal id.
type ReportRegisterResponse struct {
	TerminalID               string `json:"terminal_id"`
	HeartbeatIntervalSeconds int    `json:"heartbeat_interval_seconds,omitempty"`
}

// ReportHeartbeatRequest is a periodic heartbeat. HTTP 409 means the boot
// generation is stale and the client MUST re-register.
type ReportHeartbeatRequest struct {
	TerminalID string `json:"terminal_id"`
	BootID     string `json:"boot_id"`
}

// ReportHeartbeatResponse may adjust the heartbeat interval (default 60s).
type ReportHeartbeatResponse struct {
	HeartbeatIntervalSeconds int `json:"heartbeat_interval_seconds,omitempty"`
}

// ReportCloseRequest ends a boot generation.
type ReportCloseRequest struct {
	BootID string `json:"boot_id"`
}
