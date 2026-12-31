package signal

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

// BackendKind selects the Hub implementation.
type BackendKind string

const (
	BackendEmbeddedWS BackendKind = "embedded-ws"
	BackendCentrifugo BackendKind = "centrifugo"
)

// Envelope is one signaling message. Payload is opaque (SDP / ICE / upgrade).
type Envelope struct {
	ID           string
	From         ids.NodeKey
	To           ids.NodeKey
	TargetBootID ids.BootID // when set, delivery requires the target's current boot id
	Kind         string
	Payload      json.RawMessage
	CreatedAt    time.Time
}

// Decision is an Interceptor verdict.
type Decision int

const (
	DecisionDeliver Decision = iota // publish now
	DecisionHold                    // held by interceptor (e.g. Click-to-Wake)
	DecisionReject                  // refuse with Reason
)

// Verdict is returned by an Interceptor.
type Verdict struct {
	Decision   Decision
	RetryAfter time.Duration // for DecisionHold, default 1500ms
	Reason     string
}

// Interceptor inspects envelopes before delivery (implemented by wake).
type Interceptor interface {
	Intercept(ctx context.Context, env Envelope, target mesh.Node) (Verdict, error)
}

// SendResult is returned to the HTTP layer.
type SendResult struct {
	Delivered  bool
	Waking     bool
	RetryAfter time.Duration
}

// Hub publishes to and serves node channels.
type Hub interface {
	Kind() BackendKind
	Publish(ctx context.Context, to ids.NodeKey, env Envelope) error
	// Handler serves the realtime channel endpoint (embedded-ws only; nil otherwise).
	Handler() http.Handler
	// IssueChannelToken returns the websocket URL + token for a node.
	IssueChannelToken(ctx context.Context, node ids.NodeKey, ttl time.Duration) (url, token string, expiresAt time.Time, err error)
}

// Router is the signal domain service.
type Router interface {
	Send(ctx context.Context, p auth.Principal, env Envelope) (SendResult, error)
	// Deliver bypasses interception (used by wake to flush held envelopes).
	Deliver(ctx context.Context, env Envelope) error
	SetInterceptor(i Interceptor)
}
