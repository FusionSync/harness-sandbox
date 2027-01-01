package slot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	southboundv1 "github.com/FusionSync/harness-control/pkg/southbound/v1"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
)

const udsBaseURL = "http://slot.local"

// UDSControlClient communicates with the in-slot headless-control service over
// the slot's private Gatekeeper Unix domain socket using the supervisor token.
type UDSControlClient struct {
	socketPath      string
	supervisorToken secret.Secret
	revealer        secret.Revealer
	httpClient      *http.Client
}

// NewUDSControlClient creates a ControlClient targeting socketPath.
func NewUDSControlClient(socketPath string, supervisorToken secret.Secret, revealer secret.Revealer) *UDSControlClient {
	if revealer == nil {
		revealer = secret.NewRevealer()
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
		DisableKeepAlives:     false,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	}
	return &UDSControlClient{
		socketPath:      socketPath,
		supervisorToken: supervisorToken,
		revealer:        revealer,
		httpClient:      &http.Client{Transport: transport},
	}
}

// CloseIdleConnections closes cached UDS connections.
func (c *UDSControlClient) CloseIdleConnections() {
	if c != nil && c.httpClient != nil {
		c.httpClient.CloseIdleConnections()
	}
}

// RuntimeState fetches GET /internal/control/runtime-state from the slot.
func (c *UDSControlClient) RuntimeState(ctx context.Context) (southboundv1.RuntimeSnapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, udsBaseURL+"/internal/control/runtime-state", nil)
	if err != nil {
		return southboundv1.RuntimeSnapshot{}, err
	}
	c.applyAuth(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return southboundv1.RuntimeSnapshot{}, fmt.Errorf("slot control runtime-state: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return southboundv1.RuntimeSnapshot{}, fmt.Errorf("slot control runtime-state: status %d: %s", resp.StatusCode, bytes.TrimSpace(body))
	}

	var snap southboundv1.RuntimeSnapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		return southboundv1.RuntimeSnapshot{}, fmt.Errorf("slot control runtime-state decode: %w", err)
	}
	return snap, nil
}

// Drain sends POST /internal/control/drain to the slot.
func (c *UDSControlClient) Drain(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, udsBaseURL+"/internal/control/drain", bytes.NewReader([]byte("{}")))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c.applyAuth(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("slot control drain: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("slot control drain: status %d: %s", resp.StatusCode, bytes.TrimSpace(body))
	}
	return nil
}

// Forward proxies a whitelisted supervisor control action (auth | bootstrap).
func (c *UDSControlClient) Forward(ctx context.Context, action southboundv1.ControlAction, body []byte) ([]byte, error) {
	switch action {
	case southboundv1.ControlAuth, southboundv1.ControlBootstrap:
	default:
		return nil, fmt.Errorf("slot control: action %q is not whitelisted", action)
	}

	if len(body) == 0 {
		body = []byte("{}")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, udsBaseURL+"/internal/control/"+string(action), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.applyAuth(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("slot control %s: %w", action, err)
	}
	defer resp.Body.Close()

	out, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("slot control %s read: %w", action, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("slot control %s: status %d: %s", action, resp.StatusCode, bytes.TrimSpace(out))
	}
	return out, nil
}

func (c *UDSControlClient) applyAuth(req *http.Request) {
	tok := c.revealer.Reveal(c.supervisorToken)
	defer secret.Zeroize(tok)
	req.Header.Set("Authorization", "Bearer "+string(tok))
}
