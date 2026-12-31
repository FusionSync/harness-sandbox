package ice

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
)

// StaticSecretSource provides an in-memory TURN shared secret.
type StaticSecretSource struct {
	sec   secret.Secret
	keyID string
}

// NewStaticSecretSource creates a SecretSource from an in-memory secret.Secret.
func NewStaticSecretSource(s secret.Secret, keyID string) *StaticSecretSource {
	if keyID == "" {
		keyID = "default"
	}
	return &StaticSecretSource{sec: s, keyID: keyID}
}

// Current returns the configured secret.
func (s *StaticSecretSource) Current(_ context.Context) (secret.Secret, string, error) {
	return s.sec, s.keyID, nil
}

// FileSecretSource reads the TURN shared secret from a file path on demand (rotation-aware).
type FileSecretSource struct {
	path     string
	revealer secret.Revealer
}

// NewFileSecretSource creates a file-backed SecretSource.
func NewFileSecretSource(path string, rev secret.Revealer) *FileSecretSource {
	if rev == nil {
		rev = secret.NewRevealer()
	}
	return &FileSecretSource{path: path, revealer: rev}
}

// Current reads the trimmed shared secret from disk.
func (f *FileSecretSource) Current(_ context.Context) (secret.Secret, string, error) {
	raw, err := os.ReadFile(f.path)
	if err != nil {
		return secret.Secret{}, "", fmt.Errorf("ice: read turn secret file: %w", err)
	}
	trimmed := strings.TrimSpace(string(raw))
	return f.revealer.FromBytes([]byte(trimmed)), f.path, nil
}

// COTURNIssuer implements Issuer producing coturn `use-auth-secret` TURN REST
// HMAC-SHA1 ephemeral credentials and libp2p circuit-relay-v2 service entries.
type COTURNIssuer struct {
	turnURLs   []string
	relays     []RelayService
	secrets    SecretSource
	revealer   secret.Revealer
	clk        clock.Clock
	defaultTTL time.Duration
	configVer  atomic.Int64
}

// IssuerConfig configures COTURNIssuer.
type IssuerConfig struct {
	TURNURLs      []string
	Relays        []RelayService
	SecretSource  SecretSource
	Revealer      secret.Revealer
	Clock         clock.Clock
	DefaultTTL    time.Duration
	ConfigVersion int64
}

// NewIssuer creates a COTURNIssuer.
func NewIssuer(cfg IssuerConfig) *COTURNIssuer {
	rev := cfg.Revealer
	if rev == nil {
		rev = secret.NewRevealer()
	}
	clk := cfg.Clock
	if clk == nil {
		clk = clock.Real()
	}
	ttl := cfg.DefaultTTL
	if ttl <= 0 {
		ttl = 12 * time.Hour
	}
	ver := cfg.ConfigVersion
	if ver <= 0 {
		ver = 1
	}
	iss := &COTURNIssuer{
		turnURLs:   append([]string(nil), cfg.TURNURLs...),
		relays:     append([]RelayService(nil), cfg.Relays...),
		secrets:    cfg.SecretSource,
		revealer:   rev,
		clk:        clk,
		defaultTTL: ttl,
	}
	iss.configVer.Store(ver)
	return iss
}

// ICEServers returns STUN entries and coturn-compatible TURN REST entries for node.
func (c *COTURNIssuer) ICEServers(ctx context.Context, node ids.NodeID, ttl time.Duration) ([]Server, error) {
	if ttl <= 0 {
		ttl = c.defaultTTL
	}
	var stunURLs, turnURLs []string
	for _, u := range c.turnURLs {
		lower := strings.ToLower(strings.TrimSpace(u))
		switch {
		case strings.HasPrefix(lower, "stun:") || strings.HasPrefix(lower, "stuns:"):
			stunURLs = append(stunURLs, u)
		case strings.HasPrefix(lower, "turn:") || strings.HasPrefix(lower, "turns:"):
			turnURLs = append(turnURLs, u)
		}
	}

	out := make([]Server, 0, 2)
	if len(stunURLs) > 0 {
		out = append(out, Server{URLs: stunURLs})
	}
	if len(turnURLs) > 0 {
		exp := c.clk.Now().UTC().Add(ttl)
		username := fmt.Sprintf("%d:%s", exp.Unix(), string(node))
		var cred string
		if c.secrets != nil {
			sec, _, err := c.secrets.Current(ctx)
			if err != nil {
				return nil, err
			}
			if !sec.IsZero() {
				keyBytes := c.revealer.Reveal(sec)
				mac := hmac.New(sha1.New, keyBytes)
				mac.Write([]byte(username))
				cred = base64.StdEncoding.EncodeToString(mac.Sum(nil))
				secret.Zeroize(keyBytes)
			}
		}
		out = append(out, Server{
			URLs:       turnURLs,
			Username:   username,
			Credential: cred,
			ExpiresAt:  exp,
		})
	}
	return out, nil
}

// Relays returns configured circuit-relay-v2 services.
func (c *COTURNIssuer) Relays(_ context.Context, _ ids.NodeID) ([]RelayService, error) {
	out := make([]RelayService, len(c.relays))
	for i, r := range c.relays {
		out[i] = RelayService{
			ID:         r.ID,
			Multiaddrs: append([]string(nil), r.Multiaddrs...),
		}
	}
	return out, nil
}

// ConfigVersion returns the monotonic ICE/Relay configuration version.
func (c *COTURNIssuer) ConfigVersion() int64 {
	return c.configVer.Load()
}

// BumpConfigVersion increments ConfigVersion (e.g. after secret or relay rotation).
func (c *COTURNIssuer) BumpConfigVersion() int64 {
	return c.configVer.Add(1)
}

// VerifyTURNCredential verifies a coturn `use-auth-secret` username/credential pair.
func VerifyTURNCredential(sharedSecret []byte, username, credential string, now time.Time) bool {
	parts := strings.SplitN(username, ":", 2)
	if len(parts) != 2 || parts[1] == "" {
		return false
	}
	expUnix, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || now.Unix() > expUnix {
		return false
	}
	mac := hmac.New(sha1.New, sharedSecret)
	mac.Write([]byte(username))
	expected := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(credential))
}
