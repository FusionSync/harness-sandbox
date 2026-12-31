package meshv1

import (
	"encoding/json"
	"time"
)

// Path prefixes for DeviceNet wire protocol.
const (
	PrefixV1     = "/v1/mesh"
	PrefixCompat = "/client"
)

// The 10 canonical DeviceNet wire protocol sub-paths appended to PrefixV1 or PrefixCompat.
const (
	PathChallenge   = "/devicenet/challenge"
	PathRegister    = "/devicenet/register"
	PathEndpoints   = "/devicenet/endpoints"
	PathReady       = "/devicenet/ready"
	PathToken       = "/devicenet/token"
	PathICEServers  = "/devicenet/ice_servers"
	PathSignal      = "/devicenet/signal"
	PathClose       = "/devicenet/close"
	PathDevices     = "/devicenet/devices"
	PathAuditReport = "/devicenet/audit/report"
)

// ChallengeRequest asks for a nonce to prove possession of the Ed25519 device key.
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
	TerminalID   string   `json:"terminal_id"`
	InstanceID   string   `json:"instance_id,omitempty"`
	DeviceNetID  string   `json:"device_net_id"`
	PublicKey    string   `json:"public_key"`
	Nonce        string   `json:"nonce"`
	Signature    string   `json:"signature"`
	BootID       string   `json:"boot_id"`
	Kind         string   `json:"kind,omitempty"`
	DisplayName  string   `json:"display_name,omitempty"`
	Hostname     string   `json:"hostname,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Endpoints    []string `json:"endpoints,omitempty"`
}

// ControlPlane is the realtime WebSocket signaling credential.
type ControlPlane struct {
	WebsocketURL string    `json:"websocket_url"`
	Token        string    `json:"token"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// ICEServer is a STUN/TURN server entry (coturn HMAC-SHA1 TURN REST credentials).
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

// RegisterResponse is returned by /devicenet/register.
type RegisterResponse struct {
	NodeID        string         `json:"node_id,omitempty"`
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

// ICEServersResponse returns fresh ICE servers dynamically loaded from relay_endpoints.
type ICEServersResponse struct {
	ICEServers []ICEServer `json:"ice_servers"`
}

// Device is one entry of the visible device directory.
type Device struct {
	NodeID            string   `json:"node_id,omitempty"`
	TerminalID        string   `json:"terminal_id"`
	DeviceNetID       string   `json:"device_net_id"`
	Kind              string   `json:"kind"`
	DisplayName       string   `json:"display_name,omitempty"`
	Hostname          string   `json:"hostname,omitempty"`
	Capabilities      []string `json:"capabilities,omitempty"`
	Online            bool     `json:"online"`
	Presence          string   `json:"presence"` // online | offline | suspended | waking
	AllowRemoteAccess bool     `json:"allow_remote_access"`
	Endpoints         []string `json:"endpoints,omitempty"`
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
	Kind           string          `json:"kind"`
	Payload        json.RawMessage `json:"payload"`
	Signature      string          `json:"signature,omitempty"`
}

// SignalResponse reports signal delivery or Click-to-Wake hold (HTTP 202).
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

// AuditReport reports a real connection audit event stored into connection_records.
type AuditReport struct {
	TerminalID string          `json:"terminal_id"`
	Event      string          `json:"event"`
	At         time.Time       `json:"at"`
	Detail     json.RawMessage `json:"detail,omitempty"`
}
