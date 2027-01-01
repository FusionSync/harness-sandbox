package instance

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
)

var (
	ErrNoCapacity             = errors.New("instance: no host with available slot capacity")
	ErrUnsupportedProvider    = errors.New("instance: compute provider is not registered")
	ErrProviderNotImplemented = errors.New("instance: provider driver is reserved for future phase and not yet implemented")
)

// Placement describes where an active instance is currently running.
type Placement struct {
	HostID      string
	ProviderRef string // e.g. "sup-01/slot_0"
	ProxyBase   string // e.g. "http://127.0.0.1:8443/v1/sandboxes/<id>/proxy"
	Epoch       int64
}

// Provider abstracts pluggable compute runtime backends.
// Concrete runtime providers implement this interface and register themselves
// into ProviderRegistry at composition time.
type Provider interface {
	Kind() string
	Start(ctx context.Context, inst store.Instance, spec store.InstanceSpec, epoch int64) (Placement, error)
	Suspend(ctx context.Context, inst store.Instance) error
	Stop(ctx context.Context, inst store.Instance) error
	Revoke(ctx context.Context, inst store.Instance) error
	ResolveProxyBase(inst store.Instance) (string, error)
}

// ProviderRegistry stores registered compute runtime providers by name so instance core
// stays decoupled from concrete runtime/extension drivers.
type ProviderRegistry struct {
	mu        sync.RWMutex
	providers map[string]Provider
}

// NewProviderRegistry creates a ProviderRegistry with only the reserved generic stubs
// (k8s_container, cloud_vm). Concrete extension providers register via Register.
func NewProviderRegistry() *ProviderRegistry {
	r := &ProviderRegistry{
		providers: make(map[string]Provider),
	}
	r.Register(store.ProviderK8sContainer, NewReservedProvider(store.ProviderK8sContainer))
	r.Register(store.ProviderCloudVM, NewReservedProvider(store.ProviderCloudVM))
	return r
}

// Register binds provider name to p (replacing any existing provider under name).
func (r *ProviderRegistry) Register(name string, p Provider) {
	name = strings.TrimSpace(name)
	if name == "" || p == nil {
		return
	}
	r.mu.Lock()
	r.providers[name] = p
	r.mu.Unlock()
}

// Unregister removes a provider by name.
func (r *ProviderRegistry) Unregister(name string) {
	r.mu.Lock()
	delete(r.providers, strings.TrimSpace(name))
	r.mu.Unlock()
}

// Get retrieves a registered provider by name.
func (r *ProviderRegistry) Get(name string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[strings.TrimSpace(name)]
	return p, ok
}

// Names returns all registered provider names sorted lexicographically.
func (r *ProviderRegistry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.providers))
	for k := range r.providers {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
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
