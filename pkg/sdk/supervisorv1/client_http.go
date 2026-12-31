package supervisorv1

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// APIError wraps a non-2xx supervisor HTTP response with its structured Error body.
type APIError struct {
	StatusCode int
	Err        Error
}

func (e *APIError) Error() string {
	if e.Err.Code != "" {
		return fmt.Sprintf("supervisorv1: http %d (%s): %s", e.StatusCode, e.Err.Code, e.Err.Message)
	}
	return fmt.Sprintf("supervisorv1: http %d: %s", e.StatusCode, e.Err.Message)
}

// ClientOption configures HTTPClient.
type ClientOption func(*HTTPClient)

// WithHTTPClient sets a custom *http.Client (e.g. configured with mTLS).
func WithHTTPClient(c *http.Client) ClientOption {
	return func(hc *HTTPClient) {
		if c != nil {
			hc.httpClient = c
		}
	}
}

// WithBearerToken configures static Authorization: Bearer authentication.
func WithBearerToken(token string) ClientOption {
	return func(hc *HTTPClient) {
		hc.bearerToken = token
	}
}

// HTTPClient is the standard-library net/http implementation of Client.
type HTTPClient struct {
	baseURL     string
	bearerToken string
	httpClient  *http.Client
}

// NewHTTPClient creates a Client targeting baseURL (e.g. "https://10.0.0.5:8443").
func NewHTTPClient(baseURL string, opts ...ClientOption) *HTTPClient {
	hc := &HTTPClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
	for _, opt := range opts {
		opt(hc)
	}
	return hc
}

// Ensure calls POST /v1/sandboxes.
func (c *HTTPClient) Ensure(ctx context.Context, req EnsureRequest) (EnsureResponse, error) {
	var out EnsureResponse
	if err := c.doJSON(ctx, http.MethodPost, RouteSandboxes, req, &out); err != nil {
		return EnsureResponse{}, err
	}
	return out, nil
}

// Get calls GET /v1/sandboxes/{id}.
func (c *HTTPClient) Get(ctx context.Context, sandboxID string) (SandboxStatus, error) {
	var out SandboxStatus
	path := fmt.Sprintf("/v1/sandboxes/%s", url.PathEscape(sandboxID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return SandboxStatus{}, err
	}
	return out, nil
}

// Drain calls POST /v1/sandboxes/{id}/drain.
func (c *HTTPClient) Drain(ctx context.Context, sandboxID string, req DrainRequest) error {
	path := fmt.Sprintf("/v1/sandboxes/%s/drain", url.PathEscape(sandboxID))
	return c.doJSON(ctx, http.MethodPost, path, req, nil)
}

// Revoke calls DELETE /v1/sandboxes/{id}[?force=true].
func (c *HTTPClient) Revoke(ctx context.Context, sandboxID string, force bool) error {
	path := fmt.Sprintf("/v1/sandboxes/%s", url.PathEscape(sandboxID))
	if force {
		path += "?force=true"
	}
	return c.doJSON(ctx, http.MethodDelete, path, nil, nil)
}

// Control calls POST /v1/sandboxes/{id}/control/{action}.
func (c *HTTPClient) Control(ctx context.Context, sandboxID string, action ControlAction, body json.RawMessage) (json.RawMessage, error) {
	path := fmt.Sprintf("/v1/sandboxes/%s/control/%s", url.PathEscape(sandboxID), url.PathEscape(string(action)))
	if len(body) == 0 {
		body = json.RawMessage("{}")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.applyAuth(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseAPIError(resp.StatusCode, raw)
	}
	return json.RawMessage(raw), nil
}

// Capacity calls GET /v1/capacity.
func (c *HTTPClient) Capacity(ctx context.Context) (Capacity, error) {
	var out Capacity
	if err := c.doJSON(ctx, http.MethodGet, RouteCapacity, nil, &out); err != nil {
		return Capacity{}, err
	}
	return out, nil
}

// ProxyBase returns the absolute data-plane base URL of a sandbox.
func (c *HTTPClient) ProxyBase(sandboxID string) string {
	return fmt.Sprintf("%s/v1/sandboxes/%s/proxy", c.baseURL, url.PathEscape(sandboxID))
}

func (c *HTTPClient) doJSON(ctx context.Context, method, path string, in any, out any) error {
	var bodyReader io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.applyAuth(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseAPIError(resp.StatusCode, raw)
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("supervisorv1: decode response: %w", err)
		}
	}
	return nil
}

func (c *HTTPClient) applyAuth(req *http.Request) {
	if c.bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearerToken)
	}
}

func parseAPIError(status int, raw []byte) error {
	var apiErr Error
	if err := json.Unmarshal(raw, &apiErr); err != nil || apiErr.Code == "" {
		apiErr = Error{
			Code:    ErrorCodeInternal,
			Message: strings.TrimSpace(string(raw)),
		}
	}
	return &APIError{StatusCode: status, Err: apiErr}
}
