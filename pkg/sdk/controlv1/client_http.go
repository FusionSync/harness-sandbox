package controlv1

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// APIError wraps a non-2xx harness-control HTTP response.
type APIError struct {
	StatusCode int
	Err        Error
}

func (e *APIError) Error() string {
	if e.Err.Code != "" {
		return fmt.Sprintf("controlv1: http %d (%s): %s", e.StatusCode, e.Err.Code, e.Err.Message)
	}
	return fmt.Sprintf("controlv1: http %d: %s", e.StatusCode, e.Err.Message)
}

// ClientOption customizes HTTPClient.
type ClientOption func(*HTTPClient)

// WithHTTPClient injects a custom *http.Client.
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

// HTTPClient is the standard-library net/http implementation of Client.
type HTTPClient struct {
	baseURL     string
	bearerToken string
	httpClient  *http.Client
}

// NewHTTPClient creates a Client targeting baseURL (e.g. "http://127.0.0.1:8080").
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

// UpsertIntent calls POST /v1/intents.
func (c *HTTPClient) UpsertIntent(ctx context.Context, intent SandboxIntent) (SandboxView, error) {
	var out SandboxView
	if err := c.doJSON(ctx, http.MethodPost, RouteIntents, intent, &out); err != nil {
		return SandboxView{}, err
	}
	return out, nil
}

// GetSandbox calls GET /v1/sandboxes/{id}.
func (c *HTTPClient) GetSandbox(ctx context.Context, sandboxID string) (SandboxView, error) {
	var out SandboxView
	path := fmt.Sprintf("/v1/sandboxes/%s", url.PathEscape(sandboxID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return SandboxView{}, err
	}
	return out, nil
}

// ListSandboxes calls GET /v1/sandboxes.
func (c *HTTPClient) ListSandboxes(ctx context.Context, opts ListOptions) ([]SandboxView, string, error) {
	path := RouteSandboxes + buildListQuery(opts)
	var resp struct {
		Sandboxes  []SandboxView `json:"sandboxes"`
		NextCursor string        `json:"nextCursor"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, "", err
	}
	return resp.Sandboxes, resp.NextCursor, nil
}

// Ensure calls POST /v1/sandboxes/{id}/ensure.
func (c *HTTPClient) Ensure(ctx context.Context, sandboxID string) (SandboxView, error) {
	var out SandboxView
	path := fmt.Sprintf("/v1/sandboxes/%s/ensure", url.PathEscape(sandboxID))
	if err := c.doJSON(ctx, http.MethodPost, path, nil, &out); err != nil {
		return SandboxView{}, err
	}
	return out, nil
}

// Suspend calls POST /v1/sandboxes/{id}/suspend.
func (c *HTTPClient) Suspend(ctx context.Context, sandboxID string) error {
	path := fmt.Sprintf("/v1/sandboxes/%s/suspend", url.PathEscape(sandboxID))
	return c.doJSON(ctx, http.MethodPost, path, nil, nil)
}

// Stop calls POST /v1/sandboxes/{id}/stop.
func (c *HTTPClient) Stop(ctx context.Context, sandboxID string) error {
	path := fmt.Sprintf("/v1/sandboxes/%s/stop", url.PathEscape(sandboxID))
	return c.doJSON(ctx, http.MethodPost, path, nil, nil)
}

// Revoke calls POST /v1/sandboxes/{id}/revoke.
func (c *HTTPClient) Revoke(ctx context.Context, sandboxID string) error {
	path := fmt.Sprintf("/v1/sandboxes/%s/revoke", url.PathEscape(sandboxID))
	return c.doJSON(ctx, http.MethodPost, path, nil, nil)
}

// ListNodes calls GET /v1/nodes.
func (c *HTTPClient) ListNodes(ctx context.Context, opts ListOptions) ([]NodeView, string, error) {
	path := RouteNodes + buildListQuery(opts)
	var resp struct {
		Nodes      []NodeView `json:"nodes"`
		NextCursor string     `json:"nextCursor"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, "", err
	}
	return resp.Nodes, resp.NextCursor, nil
}

// GetNode calls GET /v1/nodes/{nodeId}.
func (c *HTTPClient) GetNode(ctx context.Context, nodeID string) (NodeView, error) {
	var out NodeView
	path := fmt.Sprintf("/v1/nodes/%s", url.PathEscape(nodeID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return NodeView{}, err
	}
	return out, nil
}

// GetNodeByExternalID calls GET /v1/nodes/by-external/{externalId}.
func (c *HTTPClient) GetNodeByExternalID(ctx context.Context, externalID string) (NodeView, error) {
	var out NodeView
	path := fmt.Sprintf("/v1/nodes/by-external/%s", url.PathEscape(externalID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return NodeView{}, err
	}
	return out, nil
}

// BatchNodeStatus calls POST /v1/nodes/batch-status.
func (c *HTTPClient) BatchNodeStatus(ctx context.Context, req BatchNodeStatusRequest) (BatchNodeStatusResponse, error) {
	var out BatchNodeStatusResponse
	if err := c.doJSON(ctx, http.MethodPost, RouteNodesBatchStatus, req, &out); err != nil {
		return BatchNodeStatusResponse{}, err
	}
	return out, nil
}

// DeleteNode calls DELETE /v1/nodes/{nodeId}.
func (c *HTTPClient) DeleteNode(ctx context.Context, nodeID string) error {
	path := fmt.Sprintf("/v1/nodes/%s", url.PathEscape(nodeID))
	return c.doJSON(ctx, http.MethodDelete, path, nil, nil)
}

// DeleteNodeByExternalID calls DELETE /v1/nodes/by-external/{externalId}.
func (c *HTTPClient) DeleteNodeByExternalID(ctx context.Context, externalID string) error {
	path := fmt.Sprintf("/v1/nodes/by-external/%s", url.PathEscape(externalID))
	return c.doJSON(ctx, http.MethodDelete, path, nil, nil)
}

// BanNode calls POST /v1/nodes/{nodeId}/ban.
func (c *HTTPClient) BanNode(ctx context.Context, nodeID string) (NodeView, error) {
	var out NodeView
	path := fmt.Sprintf("/v1/nodes/%s/ban", url.PathEscape(nodeID))
	if err := c.doJSON(ctx, http.MethodPost, path, nil, &out); err != nil {
		return NodeView{}, err
	}
	return out, nil
}

// UnbanNode calls POST /v1/nodes/{nodeId}/unban.
func (c *HTTPClient) UnbanNode(ctx context.Context, nodeID string) (NodeView, error) {
	var out NodeView
	path := fmt.Sprintf("/v1/nodes/%s/unban", url.PathEscape(nodeID))
	if err := c.doJSON(ctx, http.MethodPost, path, nil, &out); err != nil {
		return NodeView{}, err
	}
	return out, nil
}

// Topology calls GET /v1/topology.
func (c *HTTPClient) Topology(ctx context.Context) (TopologyResponse, error) {
	var out TopologyResponse
	if err := c.doJSON(ctx, http.MethodGet, RouteTopology, nil, &out); err != nil {
		return TopologyResponse{}, err
	}
	return out, nil
}

// RevokePrincipal calls POST /v1/principals/{userId}/revoke.
func (c *HTTPClient) RevokePrincipal(ctx context.Context, userID string, req PrincipalRevokeRequest) (PrincipalRevokeResponse, error) {
	var out PrincipalRevokeResponse
	path := fmt.Sprintf("/v1/principals/%s/revoke", url.PathEscape(userID))
	if err := c.doJSON(ctx, http.MethodPost, path, req, &out); err != nil {
		return PrincipalRevokeResponse{}, err
	}
	return out, nil
}

// SimulatePolicy calls POST /v1/policy/simulate.
func (c *HTTPClient) SimulatePolicy(ctx context.Context, req PolicySimulateRequest) (PolicySimulateResponse, error) {
	var out PolicySimulateResponse
	if err := c.doJSON(ctx, http.MethodPost, RoutePolicySimulate, req, &out); err != nil {
		return PolicySimulateResponse{}, err
	}
	return out, nil
}

// ScalerMetrics calls GET /v1/scaler/metrics.
func (c *HTTPClient) ScalerMetrics(ctx context.Context) (ScalerMetrics, error) {
	var out ScalerMetrics
	if err := c.doJSON(ctx, http.MethodGet, RouteScalerMetrics, nil, &out); err != nil {
		return ScalerMetrics{}, err
	}
	return out, nil
}

// TunnelBase returns the absolute data-plane proxy base URL for sandboxID.
func (c *HTTPClient) TunnelBase(sandboxID string) string {
	return fmt.Sprintf("%s/v1/sandboxes/%s/proxy", c.baseURL, url.PathEscape(sandboxID))
}

func (c *HTTPClient) doJSON(ctx context.Context, method, path string, in, out any) error {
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
	if c.bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearerToken)
	}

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
			return fmt.Errorf("controlv1: decode response: %w", err)
		}
	}
	return nil
}

func parseAPIError(status int, raw []byte) error {
	var apiErr Error
	if err := json.Unmarshal(raw, &apiErr); err != nil || apiErr.Code == "" {
		apiErr = Error{Code: "internal", Message: strings.TrimSpace(string(raw))}
	}
	return &APIError{StatusCode: status, Err: apiErr}
}

func buildListQuery(opts ListOptions) string {
	q := url.Values{}
	if opts.Cursor != "" {
		q.Set("cursor", opts.Cursor)
	}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}
