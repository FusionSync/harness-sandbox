package meshv1

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// APIError wraps a non-2xx meshv1 HTTP response (including 409 stale boot).
type APIError struct {
	StatusCode int
	Body       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("meshv1: http %d: %s", e.StatusCode, e.Body)
}

// ClientOption configures HTTPClient.
type ClientOption func(*HTTPClient)

// WithHTTPClient sets a custom *http.Client.
func WithHTTPClient(c *http.Client) ClientOption {
	return func(hc *HTTPClient) {
		if c != nil {
			hc.httpClient = c
		}
	}
}

// WithBearerToken configures Authorization: Bearer authentication.
func WithBearerToken(token string) ClientOption {
	return func(hc *HTTPClient) {
		hc.bearerToken = token
	}
}

// HTTPClient is a standard-library client for all 15 meshv1 endpoints,
// supporting both PrefixV1 ("/v1/mesh") and PrefixCompat ("/client").
type HTTPClient struct {
	baseURL     string
	prefix      string
	bearerToken string
	httpClient  *http.Client
}

// NewHTTPClient builds a meshv1 HTTPClient targeting baseURL + prefix.
func NewHTTPClient(baseURL, prefix string, opts ...ClientOption) *HTTPClient {
	if prefix == "" {
		prefix = PrefixV1
	}
	hc := &HTTPClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		prefix:  strings.TrimRight(prefix, "/"),
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
		},
	}
	for _, opt := range opts {
		opt(hc)
	}
	return hc
}

func (c *HTTPClient) Challenge(ctx context.Context, req ChallengeRequest) (ChallengeResponse, error) {
	var out ChallengeResponse
	_, err := c.post(ctx, PathChallenge, req, &out)
	return out, err
}

func (c *HTTPClient) Register(ctx context.Context, req RegisterRequest) (RegisterResponse, error) {
	var out RegisterResponse
	_, err := c.post(ctx, PathRegister, req, &out)
	return out, err
}

func (c *HTTPClient) UpdateEndpoints(ctx context.Context, req EndpointsRequest) error {
	_, err := c.post(ctx, PathEndpoints, req, nil)
	return err
}

func (c *HTTPClient) Ready(ctx context.Context, req ReadyRequest) error {
	_, err := c.post(ctx, PathReady, req, nil)
	return err
}

func (c *HTTPClient) Token(ctx context.Context, terminalID string) (TokenResponse, error) {
	var out TokenResponse
	_, err := c.post(ctx, PathToken, map[string]string{"terminal_id": terminalID}, &out)
	return out, err
}

func (c *HTTPClient) ICEServers(ctx context.Context, terminalID string) (ICEServersResponse, error) {
	var out ICEServersResponse
	_, err := c.post(ctx, PathICEServers, map[string]string{"terminal_id": terminalID}, &out)
	return out, err
}

func (c *HTTPClient) Devices(ctx context.Context) (DevicesResponse, error) {
	var out DevicesResponse
	_, err := c.post(ctx, PathDevices, map[string]any{}, &out)
	return out, err
}

// Signal posts a signaling message and also returns the HTTP status code (200 vs 202).
func (c *HTTPClient) Signal(ctx context.Context, req SignalRequest) (SignalResponse, int, error) {
	var out SignalResponse
	status, err := c.post(ctx, PathSignal, req, &out)
	return out, status, err
}

func (c *HTTPClient) Close(ctx context.Context, req CloseRequest) error {
	_, err := c.post(ctx, PathClose, req, nil)
	return err
}

func (c *HTTPClient) AuditReport(ctx context.Context, req AuditReport) error {
	_, err := c.post(ctx, PathAuditReport, req, nil)
	return err
}

func (c *HTTPClient) TerminalDetail(ctx context.Context, req TerminalDetailRequest) (Device, error) {
	var out Device
	_, err := c.post(ctx, PathTerminalDetail, req, &out)
	return out, err
}

func (c *HTTPClient) TerminalUpdate(ctx context.Context, req TerminalUpdateRequest) (Device, error) {
	var out Device
	_, err := c.post(ctx, PathTerminalUpdate, req, &out)
	return out, err
}

func (c *HTTPClient) ReportRegister(ctx context.Context, req ReportRegisterRequest) (ReportRegisterResponse, error) {
	var out ReportRegisterResponse
	_, err := c.post(ctx, PathReportRegister, req, &out)
	return out, err
}

func (c *HTTPClient) ReportHeartbeat(ctx context.Context, req ReportHeartbeatRequest) (ReportHeartbeatResponse, error) {
	var out ReportHeartbeatResponse
	_, err := c.post(ctx, PathReportHeartbeat, req, &out)
	return out, err
}

func (c *HTTPClient) ReportClose(ctx context.Context, req ReportCloseRequest) error {
	_, err := c.post(ctx, PathReportClose, req, nil)
	return err
}

func (c *HTTPClient) post(ctx context.Context, subPath string, in, out any) (int, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+c.prefix+subPath, bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearerToken)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, &APIError{StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(body))}
	}
	if out != nil && len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, out); err != nil {
			return resp.StatusCode, fmt.Errorf("meshv1: decode response: %w", err)
		}
	}
	return resp.StatusCode, nil
}
