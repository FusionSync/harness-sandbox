package signal

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
)

// CentrifugoConfig configures the external Centrifugo HTTP publish Hub adapter.
type CentrifugoConfig struct {
	APIURL      string // e.g. "http://centrifugo:8000/api"
	PublicWSURL string // e.g. "wss://signal.example/connection/websocket"
	APIKey      secret.Secret
	TokenSecret secret.Secret
	Revealer    secret.Revealer
	HTTPClient  *http.Client
	Clock       clock.Clock
}

// CentrifugoHub implements Hub by publishing signaling envelopes to a Centrifugo server over HTTP.
type CentrifugoHub struct {
	cfg        CentrifugoConfig
	httpClient *http.Client
	revealer   secret.Revealer
	clk        clock.Clock
}

// NewCentrifugoHub builds a CentrifugoHub adapter.
func NewCentrifugoHub(cfg CentrifugoConfig) *CentrifugoHub {
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Second}
	}
	rev := cfg.Revealer
	if rev == nil {
		rev = secret.NewRevealer()
	}
	clk := cfg.Clock
	if clk == nil {
		clk = clock.Real()
	}
	return &CentrifugoHub{
		cfg:        cfg,
		httpClient: hc,
		revealer:   rev,
		clk:        clk,
	}
}

// Kind implements Hub.
func (c *CentrifugoHub) Kind() BackendKind { return BackendCentrifugo }

// Handler returns nil because Centrifugo serves WebSocket connections externally.
func (c *CentrifugoHub) Handler() http.Handler { return nil }

// Publish sends a Centrifugo HTTP API publish command targeting channel "node:<nodeKey>".
func (c *CentrifugoHub) Publish(ctx context.Context, to ids.NodeKey, env Envelope) error {
	body, err := json.Marshal(map[string]any{
		"method": "publish",
		"params": map[string]any{
			"channel": "node:" + to.String(),
			"data":    env,
		},
	})
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(c.cfg.APIURL, "/")
	if !strings.HasSuffix(endpoint, "/api") {
		endpoint += "/api"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if !c.cfg.APIKey.IsZero() {
		key := c.revealer.Reveal(c.cfg.APIKey)
		req.Header.Set("X-API-Key", string(key))
		secret.Zeroize(key)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("signal: centrifugo publish: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("signal: centrifugo status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}

// IssueChannelToken mints an HS256 Centrifugo connection JWT scoped to node.
func (c *CentrifugoHub) IssueChannelToken(_ context.Context, node ids.NodeKey, ttl time.Duration) (string, string, time.Time, error) {
	if ttl <= 0 {
		ttl = time.Hour
	}
	exp := c.clk.Now().UTC().Add(ttl)
	hdr, _ := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	clm, _ := json.Marshal(map[string]any{
		"sub":      node.String(),
		"channels": []string{"node:" + node.String()},
		"exp":      exp.Unix(),
	})
	input := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(clm)
	keyBytes := c.revealer.Reveal(c.cfg.TokenSecret)
	mac := hmac.New(sha256.New, keyBytes)
	mac.Write([]byte(input))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	secret.Zeroize(keyBytes)
	return c.cfg.PublicWSURL, input + "." + sig, exp, nil
}
