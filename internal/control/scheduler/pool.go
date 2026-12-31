package scheduler

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

// SupervisorNode represents one registered harness-supervisor Pod in the pool.
type SupervisorNode struct {
	Pod           ids.PodName           `json:"pod"`
	BaseURL       string                `json:"baseUrl"`
	Backend       BackendKind           `json:"backend"`
	Draining      bool                  `json:"draining"`
	LastCapacity  supervisorv1.Capacity `json:"lastCapacity"`
	LastHeartbeat time.Time             `json:"lastHeartbeat"`
}

// SupervisorPool maintains the set of known supervisor Pods and their endpoints.
type SupervisorPool struct {
	clk   clock.Clock
	mu    sync.RWMutex
	nodes map[ids.PodName]SupervisorNode
}

// NewSupervisorPool creates an empty SupervisorPool.
func NewSupervisorPool(clk clock.Clock) *SupervisorPool {
	if clk == nil {
		clk = clock.Real()
	}
	return &SupervisorPool{
		clk:   clk,
		nodes: make(map[ids.PodName]SupervisorNode),
	}
}

// Register adds or updates a supervisor Pod in the pool.
func (p *SupervisorPool) Register(pod ids.PodName, baseURL string, backend BackendKind) {
	if backend == "" {
		backend = BackendSharedPool
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	now := p.clk.Now().UTC()

	p.mu.Lock()
	defer p.mu.Unlock()
	cur := p.nodes[pod]
	cur.Pod = pod
	cur.BaseURL = baseURL
	cur.Backend = backend
	cur.LastHeartbeat = now
	p.nodes[pod] = cur
}

// Heartbeat records a supervisor's latest capacity report.
func (p *SupervisorPool) Heartbeat(pod ids.PodName, baseURL string, cap supervisorv1.Capacity) {
	now := p.clk.Now().UTC()
	p.mu.Lock()
	defer p.mu.Unlock()
	cur := p.nodes[pod]
	cur.Pod = pod
	if baseURL != "" {
		cur.BaseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	}
	if cur.Backend == "" {
		cur.Backend = BackendSharedPool
	}
	cur.Draining = cap.Draining
	cur.LastCapacity = cap
	cur.LastHeartbeat = now
	p.nodes[pod] = cur
}

// SetDraining marks a supervisor Pod as draining (excluded from new placements).
func (p *SupervisorPool) SetDraining(pod ids.PodName, draining bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if cur, ok := p.nodes[pod]; ok {
		cur.Draining = draining
		cur.LastCapacity.Draining = draining
		p.nodes[pod] = cur
	}
}

// Unregister removes a supervisor Pod from the pool.
func (p *SupervisorPool) Unregister(pod ids.PodName) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.nodes, pod)
}

// Get returns a registered supervisor Pod by name.
func (p *SupervisorPool) Get(pod ids.PodName) (SupervisorNode, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	n, ok := p.nodes[pod]
	return n, ok
}

// List returns all registered supervisor Pods (optionally filtered by backend kind), sorted by name.
func (p *SupervisorPool) List(kind BackendKind) []SupervisorNode {
	p.mu.RLock()
	out := make([]SupervisorNode, 0, len(p.nodes))
	for _, n := range p.nodes {
		if kind != "" && n.Backend != kind {
			continue
		}
		out = append(out, n)
	}
	p.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Pod < out[j].Pod })
	return out
}
