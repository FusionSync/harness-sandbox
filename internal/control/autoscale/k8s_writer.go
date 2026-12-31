package autoscale

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MemoryCostWriter records pod-deletion-cost writes in memory (tests and local mode).
type MemoryCostWriter struct {
	mu    sync.RWMutex
	costs map[string]int
}

// NewMemoryCostWriter builds a MemoryCostWriter.
func NewMemoryCostWriter() *MemoryCostWriter {
	return &MemoryCostWriter{costs: make(map[string]int)}
}

// Write records the pod-deletion-cost for namespace/pod.
func (w *MemoryCostWriter) Write(_ context.Context, namespace, pod string, cost int) error {
	w.mu.Lock()
	w.costs[namespace+"/"+pod] = cost
	w.mu.Unlock()
	return nil
}

// Get retrieves the last written deletion cost.
func (w *MemoryCostWriter) Get(namespace, pod string) (int, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	v, ok := w.costs[namespace+"/"+pod]
	return v, ok
}

// InClusterCostWriter patches controller.kubernetes.io/pod-deletion-cost using
// the Kubernetes REST API and ServiceAccount token (zero external dependencies).
type InClusterCostWriter struct {
	apiBaseURL string
	tokenPath  string
	httpClient *http.Client
}

// NewInClusterCostWriter creates a zero-dependency K8s pod-deletion-cost patcher.
func NewInClusterCostWriter(apiBaseURL, tokenPath, caCertPath string) (*InClusterCostWriter, error) {
	if apiBaseURL == "" {
		host := os.Getenv("KUBERNETES_SERVICE_HOST")
		port := os.Getenv("KUBERNETES_SERVICE_PORT")
		if host != "" && port != "" {
			apiBaseURL = fmt.Sprintf("https://%s:%s", host, port)
		}
	}
	if tokenPath == "" {
		tokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if caCertPath != "" {
		pemBytes, err := os.ReadFile(caCertPath)
		if err != nil {
			return nil, fmt.Errorf("autoscale: read k8s ca cert: %w", err)
		}
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(pemBytes)
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &InClusterCostWriter{
		apiBaseURL: strings.TrimRight(apiBaseURL, "/"),
		tokenPath:  tokenPath,
		httpClient: &http.Client{Transport: transport, Timeout: 5 * time.Second},
	}, nil
}

// Write issues a strategic-merge PATCH to update the pod-deletion-cost annotation.
func (w *InClusterCostWriter) Write(ctx context.Context, namespace, pod string, cost int) error {
	if w.apiBaseURL == "" {
		return fmt.Errorf("autoscale: kubernetes api base URL not configured")
	}
	tokBytes, err := os.ReadFile(w.tokenPath)
	if err != nil {
		return fmt.Errorf("autoscale: read serviceaccount token: %w", err)
	}
	patchBody, err := json.Marshal(map[string]any{
		"metadata": map[string]any{
			"annotations": map[string]string{
				DeletionCostAnnotation: strconv.Itoa(cost),
			},
		},
	})
	if err != nil {
		return err
	}
	endpoint := fmt.Sprintf("%s/api/v1/namespaces/%s/pods/%s",
		w.apiBaseURL, url.PathEscape(namespace), url.PathEscape(pod))
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, endpoint, bytes.NewReader(patchBody))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/strategic-merge-patch+json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(tokBytes)))

	resp, err := w.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("autoscale: patch pod %s/%s failed (%d): %s", namespace, pod, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}
