package controlv1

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

// HTTPClient implements Client over net/http.
type HTTPClient struct {
	baseURL     string
	bearerToken string
	httpClient  *http.Client
}

// NewHTTPClient creates an HTTPClient targeting baseURL.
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

func (c *HTTPClient) Setup(ctx context.Context, username, password, displayName string) (AuthTokenResponse, error) {
	var out AuthTokenResponse
	err := c.doJSON(ctx, http.MethodPost, RouteAuthSetup, map[string]string{
		"username":    username,
		"password":    password,
		"displayName": displayName,
	}, &out)
	return out, err
}

func (c *HTTPClient) Login(ctx context.Context, username, password string) (AuthTokenResponse, error) {
	var out AuthTokenResponse
	err := c.doJSON(ctx, http.MethodPost, RouteAuthLogin, map[string]string{
		"username": username,
		"password": password,
	}, &out)
	return out, err
}

func (c *HTTPClient) CreateInstance(ctx context.Context, req CreateInstanceRequest) (InstanceView, error) {
	var out InstanceView
	err := c.doJSON(ctx, http.MethodPost, RouteInstances, req, &out)
	return out, err
}

func (c *HTTPClient) GetInstance(ctx context.Context, instanceID string) (InstanceView, error) {
	var out InstanceView
	err := c.doJSON(ctx, http.MethodGet, "/v1/instances/"+url.PathEscape(instanceID), nil, &out)
	return out, err
}

func (c *HTTPClient) ListInstances(ctx context.Context) ([]InstanceView, error) {
	var resp struct {
		Instances []InstanceView `json:"instances"`
	}
	err := c.doJSON(ctx, http.MethodGet, RouteInstances, nil, &resp)
	return resp.Instances, err
}

func (c *HTTPClient) StartInstance(ctx context.Context, instanceID string) (InstanceView, error) {
	var out InstanceView
	err := c.doJSON(ctx, http.MethodPost, "/v1/instances/"+url.PathEscape(instanceID)+"/start", nil, &out)
	return out, err
}

func (c *HTTPClient) SuspendInstance(ctx context.Context, instanceID string) (InstanceView, error) {
	var out InstanceView
	err := c.doJSON(ctx, http.MethodPost, "/v1/instances/"+url.PathEscape(instanceID)+"/suspend", nil, &out)
	return out, err
}

func (c *HTTPClient) StopInstance(ctx context.Context, instanceID string) (InstanceView, error) {
	var out InstanceView
	err := c.doJSON(ctx, http.MethodPost, "/v1/instances/"+url.PathEscape(instanceID)+"/stop", nil, &out)
	return out, err
}

func (c *HTTPClient) DeleteInstance(ctx context.Context, instanceID string) error {
	return c.doJSON(ctx, http.MethodDelete, "/v1/instances/"+url.PathEscape(instanceID), nil, nil)
}

func (c *HTTPClient) ListNodes(ctx context.Context) ([]NodeView, error) {
	var resp struct {
		Nodes []NodeView `json:"nodes"`
	}
	err := c.doJSON(ctx, http.MethodGet, RouteNodes, nil, &resp)
	return resp.Nodes, err
}

func (c *HTTPClient) GetNode(ctx context.Context, nodeID string) (NodeView, error) {
	var out NodeView
	err := c.doJSON(ctx, http.MethodGet, "/v1/nodes/"+url.PathEscape(nodeID), nil, &out)
	return out, err
}

func (c *HTTPClient) ArchiveNode(ctx context.Context, nodeID string) (NodeView, error) {
	var out NodeView
	err := c.doJSON(ctx, http.MethodPost, "/v1/nodes/"+url.PathEscape(nodeID)+"/archive", nil, &out)
	return out, err
}

func (c *HTTPClient) RegisterHost(ctx context.Context, hostID, baseURL, provider string) (HostView, error) {
	var out HostView
	err := c.doJSON(ctx, http.MethodPost, RouteHostsRegister, map[string]string{
		"hostId":   hostID,
		"baseUrl":  baseURL,
		"provider": provider,
	}, &out)
	return out, err
}

func (c *HTTPClient) TunnelBase(instanceID string) string {
	return fmt.Sprintf("%s/v1/instances/%s/proxy", c.baseURL, url.PathEscape(instanceID))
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
		var apiErr Error
		if err := json.Unmarshal(raw, &apiErr); err != nil || apiErr.Code == "" {
			apiErr = Error{Code: "internal", Message: strings.TrimSpace(string(raw))}
		}
		return &APIError{StatusCode: resp.StatusCode, Err: apiErr}
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("controlv1: decode response: %w", err)
		}
	}
	return nil
}
