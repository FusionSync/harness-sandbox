package ice

import (
	"context"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
)

// Server is one ICE server entry.
type Server struct {
	URLs       []string
	Username   string
	Credential string
	ExpiresAt  time.Time
}

// RelayService is one circuit-relay-v2 service.
type RelayService struct {
	ID         string
	Multiaddrs []string
}

// SecretSource returns the current TURN shared secret (rotation-aware).
type SecretSource interface {
	Current(ctx context.Context) (s secret.Secret, keyID string, err error)
}

// Issuer issues per-node ICE/Relay configuration.
type Issuer interface {
	ICEServers(ctx context.Context, node ids.NodeID, ttl time.Duration) ([]Server, error)
	Relays(ctx context.Context, node ids.NodeID) ([]RelayService, error)
	ConfigVersion() int64
}
