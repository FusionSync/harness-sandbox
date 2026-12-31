package scheduler

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/lease"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

// HTTPClientFactory creates supervisorv1.HTTPClient instances for supervisor Pods.
type HTTPClientFactory struct {
	httpClient  *http.Client
	bearerToken secret.Secret
	revealer    secret.Revealer
}

// NewHTTPClientFactory builds a SupervisorClientFactory backed by pkg/sdk/supervisorv1.
func NewHTTPClientFactory(httpClient *http.Client, bearerToken secret.Secret, rev secret.Revealer) *HTTPClientFactory {
	if rev == nil {
		rev = secret.NewRevealer()
	}
	return &HTTPClientFactory{
		httpClient:  httpClient,
		bearerToken: bearerToken,
		revealer:    rev,
	}
}

// For returns a supervisorv1.Client targeting baseURL.
func (f *HTTPClientFactory) For(_ ids.PodName, baseURL string) supervisorv1.Client {
	var opts []supervisorv1.ClientOption
	if f.httpClient != nil {
		opts = append(opts, supervisorv1.WithHTTPClient(f.httpClient))
	}
	if !f.bearerToken.IsZero() {
		raw := f.revealer.Reveal(f.bearerToken)
		opts = append(opts, supervisorv1.WithBearerToken(string(raw)))
		secret.Zeroize(raw)
	}
	return supervisorv1.NewHTTPClient(baseURL, opts...)
}

// SharedPoolBackend implements RuntimeBackend over multi-slot harness-supervisor
// Pods strictly via pkg/sdk/supervisorv1.Client.
type SharedPoolBackend struct {
	kind    BackendKind
	pool    *SupervisorPool
	clients SupervisorClientFactory
	packer  Packer
	clk     clock.Clock
}

// NewSharedPoolBackend constructs a RuntimeBackend for BackendSharedPool (or BackendAgentSandbox).
func NewSharedPoolBackend(kind BackendKind, pool *SupervisorPool, clients SupervisorClientFactory, packer Packer, clk clock.Clock) *SharedPoolBackend {
	if kind == "" {
		kind = BackendSharedPool
	}
	if packer == nil {
		packer = NewBinPacker()
	}
	if clk == nil {
		clk = clock.Real()
	}
	return &SharedPoolBackend{
		kind:    kind,
		pool:    pool,
		clients: clients,
		packer:  packer,
		clk:     clk,
	}
}

// Kind implements RuntimeBackend.
func (b *SharedPoolBackend) Kind() BackendKind { return b.kind }

// Capacities queries GET /v1/capacity across all registered Pods in parallel.
func (b *SharedPoolBackend) Capacities(ctx context.Context) ([]PodCapacity, error) {
	nodes := b.pool.List(b.kind)
	if len(nodes) == 0 {
		return nil, nil
	}

	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		out = make([]PodCapacity, 0, len(nodes))
	)
	for _, n := range nodes {
		wg.Add(1)
		go func(node SupervisorNode) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			client := b.clients.For(node.Pod, node.BaseURL)
			capResp, err := client.Capacity(cctx)
			if err != nil {
				return
			}
			if node.Draining {
				capResp.Draining = true
			}
			b.pool.Heartbeat(node.Pod, node.BaseURL, capResp)
			mu.Lock()
			out = append(out, PodCapacity{
				Pod:       node.Pod,
				BaseURL:   node.BaseURL,
				Capacity:  capResp,
				SampledAt: b.clk.Now().UTC(),
			})
			mu.Unlock()
		}(n)
	}
	wg.Wait()
	return out, nil
}

// Ensure selects a Pod via bin-packing and invokes POST /v1/sandboxes with the fencing lease epoch.
func (b *SharedPoolBackend) Ensure(ctx context.Context, in Intent, l lease.Lease) (Placement, error) {
	caps, err := b.Capacities(ctx)
	if err != nil {
		return Placement{}, err
	}
	pod, err := b.packer.Place(in, caps)
	if err != nil {
		return Placement{}, err
	}
	node, ok := b.pool.Get(pod)
	if !ok {
		return Placement{}, ErrNoCapacity
	}

	mounts := in.Mounts
	if len(mounts) == 0 {
		mounts = []supervisorv1.Mount{
			{Kind: supervisorv1.MountDSHHome, Source: fmt.Sprintf("sandboxes/%s/dsh-home", in.SandboxID)},
			{Kind: supervisorv1.MountWorkspace, Source: fmt.Sprintf("sandboxes/%s/workspace", in.SandboxID)},
		}
	}

	client := b.clients.For(node.Pod, node.BaseURL)
	resp, err := client.Ensure(ctx, supervisorv1.EnsureRequest{
		SandboxID:     string(in.SandboxID),
		Generation:    in.Generation,
		Mode:          in.Mode,
		PluginContext: in.PluginContext,
		Mounts:        mounts,
		Limits:        in.Limits,
		Network:       in.Network,
		Idle:          in.Idle,
		Lease: supervisorv1.Lease{
			Epoch:     int64(l.Epoch),
			Holder:    string(pod),
			ExpiresAt: l.ExpiresAt,
		},
	})
	if err != nil {
		return Placement{}, err
	}

	return Placement{
		SandboxID: in.SandboxID,
		Pod:       pod,
		Slot:      ids.SlotIndex(resp.Slot),
		Epoch:     l.Epoch,
		ProxyBase: client.ProxyBase(string(in.SandboxID)),
	}, nil
}

// Drain gracefully drains a placed sandbox on its supervisor.
func (b *SharedPoolBackend) Drain(ctx context.Context, p Placement, deadline time.Duration) error {
	node, ok := b.pool.Get(p.Pod)
	if !ok {
		return nil
	}
	secs := int(deadline / time.Second)
	if secs <= 0 {
		secs = 30
	}
	client := b.clients.For(node.Pod, node.BaseURL)
	return client.Drain(ctx, string(p.SandboxID), supervisorv1.DrainRequest{DeadlineSeconds: secs})
}

// Revoke force-revokes a placed sandbox (<2s) on its supervisor.
func (b *SharedPoolBackend) Revoke(ctx context.Context, p Placement) error {
	node, ok := b.pool.Get(p.Pod)
	if !ok {
		return nil
	}
	client := b.clients.For(node.Pod, node.BaseURL)
	return client.Revoke(ctx, string(p.SandboxID), true)
}

// Status queries GET /v1/sandboxes/{id} on the placed supervisor.
func (b *SharedPoolBackend) Status(ctx context.Context, p Placement) (supervisorv1.SandboxStatus, error) {
	node, ok := b.pool.Get(p.Pod)
	if !ok {
		return supervisorv1.SandboxStatus{}, ErrNotFound
	}
	client := b.clients.For(node.Pod, node.BaseURL)
	return client.Get(ctx, string(p.SandboxID))
}
