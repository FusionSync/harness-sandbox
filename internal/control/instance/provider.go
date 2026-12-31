package instance

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

var (
	ErrNoCapacity             = errors.New("instance: no host with available slot capacity")
	ErrProviderNotImplemented = errors.New("instance: provider driver is reserved for future phase and not yet implemented")
)

// Placement describes where an active instance is currently running.
type Placement struct {
	HostID      string
	ProviderRef string // e.g. "sup-01/slot_0"
	ProxyBase   string // e.g. "http://127.0.0.1:8443/v1/sandboxes/<id>/proxy"
	Epoch       int64
}

// Provider abstracts runtime backends (sandbox_slot implemented; k8s_container & cloud_vm reserved).
type Provider interface {
	Kind() string
	Start(ctx context.Context, inst store.Instance, spec store.InstanceSpec, epoch int64) (Placement, error)
	Suspend(ctx context.Context, inst store.Instance) error
	Stop(ctx context.Context, inst store.Instance) error
	Revoke(ctx context.Context, inst store.Instance) error
	ResolveProxyBase(inst store.Instance) (string, error)
}

// SandboxSlotProvider implements the `sandbox_slot` provider talking to fixed-container
// `harness-supervisor` instances over pkg/sdk/supervisorv1.
type SandboxSlotProvider struct {
	hosts       *HostRegistry
	bearerToken string
	httpClient  *http.Client
}

// NewSandboxSlotProvider constructs the fixed-container harness-supervisor driver.
func NewSandboxSlotProvider(hosts *HostRegistry, bearerToken string, httpClient *http.Client) *SandboxSlotProvider {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &SandboxSlotProvider{
		hosts:       hosts,
		bearerToken: strings.TrimSpace(bearerToken),
		httpClient:  httpClient,
	}
}

func (p *SandboxSlotProvider) Kind() string { return store.ProviderSandboxSlot }

func (p *SandboxSlotProvider) clientFor(baseURL string) *supervisorv1.HTTPClient {
	opts := []supervisorv1.ClientOption{supervisorv1.WithHTTPClient(p.httpClient)}
	if p.bearerToken != "" {
		opts = append(opts, supervisorv1.WithBearerToken(p.bearerToken))
	}
	return supervisorv1.NewHTTPClient(baseURL, opts...)
}

// Start picks a fixed-container host via bin-packing (preferring most-used host with warm capacity)
// and calls harness-supervisor Ensure with the CAS fencing LeaseEpoch.
func (p *SandboxSlotProvider) Start(ctx context.Context, inst store.Instance, spec store.InstanceSpec, epoch int64) (Placement, error) {
	hosts := p.hosts.List()
	type candidate struct {
		host HostNode
		cap  supervisorv1.Capacity
	}
	var candidates []candidate
	for _, h := range hosts {
		if h.Provider != "" && h.Provider != store.ProviderSandboxSlot {
			continue
		}
		if h.Draining {
			continue
		}
		capSnap, err := p.clientFor(h.BaseURL).Capacity(ctx)
		if err != nil {
			continue
		}
		p.hosts.Heartbeat(h.HostID, h.BaseURL, capSnap, 0, 0)
		if capSnap.Draining || capSnap.SlotsWarm <= 0 {
			continue
		}
		candidates = append(candidates, candidate{host: h, cap: capSnap})
	}
	if len(candidates) == 0 {
		return Placement{}, ErrNoCapacity
	}

	// Bin-pack onto the fullest non-draining host with warm slots (tie-break by HostID).
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].cap.SlotsUsed != candidates[j].cap.SlotsUsed {
			return candidates[i].cap.SlotsUsed > candidates[j].cap.SlotsUsed
		}
		return candidates[i].host.HostID < candidates[j].host.HostID
	})

	chosen := candidates[0].host
	sbID := inst.ID.String()

	mounts := []supervisorv1.Mount{
		{Kind: supervisorv1.MountDSHHome, Source: "sandboxes/" + sbID + "/dsh-home"},
		{Kind: supervisorv1.MountWorkspace, Source: "sandboxes/" + sbID + "/workspace"},
	}
	for _, m := range spec.Mounts {
		if m.Source != "" {
			mounts = append(mounts, supervisorv1.Mount{
				Kind:     supervisorv1.MountKind(m.Name),
				Source:   m.Source,
				Target:   m.Target,
				ReadOnly: m.ReadOnly,
			})
		}
	}

	resp, err := p.clientFor(chosen.BaseURL).Ensure(ctx, supervisorv1.EnsureRequest{
		SandboxID:  sbID,
		Generation: epoch,
		Mode:       supervisorv1.ModeCloudHost,
		Mounts:     mounts,
		Limits: supervisorv1.Limits{
			CPUMilli:  spec.Limits.CPUMilli,
			MemoryMiB: spec.Limits.MemoryMiB,
			Pids:      spec.Limits.PIDs,
		},
		Idle: supervisorv1.IdlePolicy{
			SuspendAfterSeconds: spec.IdleSuspendSeconds,
		},
		Lease: supervisorv1.Lease{
			Epoch:  epoch,
			Holder: chosen.HostID,
		},
	})
	if err != nil {
		return Placement{}, err
	}

	// Refresh host capacity after ensure.
	if capAfter, cerr := p.clientFor(chosen.BaseURL).Capacity(ctx); cerr == nil {
		p.hosts.Heartbeat(chosen.HostID, chosen.BaseURL, capAfter, 0, 0)
	}

	return Placement{
		HostID:      chosen.HostID,
		ProviderRef: fmt.Sprintf("%s/slot_%d", chosen.HostID, resp.Slot),
		ProxyBase:   strings.TrimRight(chosen.BaseURL, "/") + "/v1/sandboxes/" + sbID + "/proxy",
		Epoch:       epoch,
	}, nil
}

func (p *SandboxSlotProvider) Suspend(ctx context.Context, inst store.Instance) error {
	host, ok := p.hostFromRef(inst.ProviderRef)
	if !ok {
		return nil
	}
	err := p.clientFor(host.BaseURL).Drain(ctx, inst.ID.String(), supervisorv1.DrainRequest{
		DeadlineSeconds: 5,
	})
	if capAfter, cerr := p.clientFor(host.BaseURL).Capacity(ctx); cerr == nil {
		p.hosts.Heartbeat(host.HostID, host.BaseURL, capAfter, 0, 0)
	}
	return ignoreNotFound(err)
}

func (p *SandboxSlotProvider) Stop(ctx context.Context, inst store.Instance) error {
	host, ok := p.hostFromRef(inst.ProviderRef)
	if !ok {
		return nil
	}
	err := p.clientFor(host.BaseURL).Drain(ctx, inst.ID.String(), supervisorv1.DrainRequest{
		DeadlineSeconds: 5,
	})
	if capAfter, cerr := p.clientFor(host.BaseURL).Capacity(ctx); cerr == nil {
		p.hosts.Heartbeat(host.HostID, host.BaseURL, capAfter, 0, 0)
	}
	return ignoreNotFound(err)
}

func (p *SandboxSlotProvider) Revoke(ctx context.Context, inst store.Instance) error {
	host, ok := p.hostFromRef(inst.ProviderRef)
	if !ok {
		return nil
	}
	err := p.clientFor(host.BaseURL).Revoke(ctx, inst.ID.String(), true)
	if capAfter, cerr := p.clientFor(host.BaseURL).Capacity(ctx); cerr == nil {
		p.hosts.Heartbeat(host.HostID, host.BaseURL, capAfter, 0, 0)
	}
	return ignoreNotFound(err)
}

func (p *SandboxSlotProvider) ResolveProxyBase(inst store.Instance) (string, error) {
	host, ok := p.hostFromRef(inst.ProviderRef)
	if !ok {
		return "", errors.New("instance: host not found for provider_ref")
	}
	return strings.TrimRight(host.BaseURL, "/") + "/v1/sandboxes/" + inst.ID.String() + "/proxy", nil
}

func (p *SandboxSlotProvider) hostFromRef(ref string) (HostNode, bool) {
	hostID, _, _ := strings.Cut(strings.TrimSpace(ref), "/")
	if hostID == "" {
		return HostNode{}, false
	}
	return p.hosts.Get(hostID)
}

func ignoreNotFound(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *supervisorv1.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
		return nil
	}
	return err
}

// ReservedProvider is a stub driver for k8s_container and cloud_vm reserved for future phases.
type ReservedProvider struct {
	kind string
}

func NewReservedProvider(kind string) *ReservedProvider { return &ReservedProvider{kind: kind} }
func (r *ReservedProvider) Kind() string                { return r.kind }
func (r *ReservedProvider) Start(context.Context, store.Instance, store.InstanceSpec, int64) (Placement, error) {
	return Placement{}, fmt.Errorf("%w: %s", ErrProviderNotImplemented, r.kind)
}
func (r *ReservedProvider) Suspend(context.Context, store.Instance) error {
	return fmt.Errorf("%w: %s", ErrProviderNotImplemented, r.kind)
}
func (r *ReservedProvider) Stop(context.Context, store.Instance) error {
	return fmt.Errorf("%w: %s", ErrProviderNotImplemented, r.kind)
}
func (r *ReservedProvider) Revoke(context.Context, store.Instance) error {
	return fmt.Errorf("%w: %s", ErrProviderNotImplemented, r.kind)
}
func (r *ReservedProvider) ResolveProxyBase(store.Instance) (string, error) {
	return "", fmt.Errorf("%w: %s", ErrProviderNotImplemented, r.kind)
}
