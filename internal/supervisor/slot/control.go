package slot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	southboundv1 "github.com/FusionSync/fusion-control/pkg/southbound/v1"
	"github.com/FusionSync/fusion-supervisor/internal/pkg/secret"
	profilesv1 "github.com/FusionSync/fusion-supervisor/profiles/v1"
)

const slotBaseURL = "http://slot.local"

// UDSControlClient communicates with an optional in-slot control service over
// the slot's ingress transport (Unix domain socket or loopback TCP).
type UDSControlClient struct {
	authToken        secret.Secret
	useAuth          bool
	revealer         secret.Revealer
	runtimeStatePath string
	drainPath        string
	actionPathPrefix string
	httpClient       *http.Client
}

// NewUDSControlClient creates a ControlClient targeting a Unix domain socket with default paths.
func NewUDSControlClient(socketPath string, supervisorToken secret.Secret, revealer secret.Revealer) *UDSControlClient {
	dialer := func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", socketPath)
	}
	return NewHTTPControlClient(dialer, profilesv1.ControlSpec{
		Enabled:          true,
		RuntimeStatePath: "/internal/control/runtime-state",
		DrainPath:        "/internal/control/drain",
		ActionPathPrefix: "/internal/control/",
		Auth:             profilesv1.HealthAuthSupervisor,
	}, supervisorToken, revealer)
}

// NewHTTPControlClient creates a profile-driven ControlClient over an arbitrary slot dialer.
func NewHTTPControlClient(
	dialer func(ctx context.Context) (net.Conn, error),
	spec profilesv1.ControlSpec,
	authToken secret.Secret,
	revealer secret.Revealer,
) *UDSControlClient {
	if revealer == nil {
		revealer = secret.NewRevealer()
	}
	rtPath := strings.TrimSpace(spec.RuntimeStatePath)
	if rtPath == "" {
		rtPath = "/internal/control/runtime-state"
	}
	drainPath := strings.TrimSpace(spec.DrainPath)
	if drainPath == "" {
		drainPath = "/internal/control/drain"
	}
	prefix := strings.TrimSpace(spec.ActionPathPrefix)
	if prefix == "" {
		prefix = "/internal/control/"
	}
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}

	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer(ctx)
		},
		DisableKeepAlives:     false,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	}
	return &UDSControlClient{
		authToken:        authToken,
		useAuth:          spec.Auth != profilesv1.HealthAuthNone && !authToken.IsZero(),
		revealer:         revealer,
		runtimeStatePath: rtPath,
		drainPath:        drainPath,
		actionPathPrefix: prefix,
		httpClient:       &http.Client{Transport: transport},
	}
}

// CloseIdleConnections closes cached connections.
func (c *UDSControlClient) CloseIdleConnections() {
	if c != nil && c.httpClient != nil {
		c.httpClient.CloseIdleConnections()
	}
}

// RuntimeState fetches GET <runtimeStatePath> from the slot.
func (c *UDSControlClient) RuntimeState(ctx context.Context) (southboundv1.RuntimeSnapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, slotBaseURL+c.runtimeStatePath, nil)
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

// Drain sends POST <drainPath> to the slot.
func (c *UDSControlClient) Drain(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, slotBaseURL+c.drainPath, bytes.NewReader([]byte("{}")))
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
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, slotBaseURL+c.actionPathPrefix+string(action), bytes.NewReader(body))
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
	if !c.useAuth {
		return
	}
	tok := c.revealer.Reveal(c.authToken)
	defer secret.Zeroize(tok)
	req.Header.Set("Authorization", "Bearer "+string(tok))
}
