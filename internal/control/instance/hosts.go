package instance

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

// HostNode represents one fixed-container runtime host running harness-supervisor.
type HostNode struct {
	HostID        string                `json:"hostId"`
	BaseURL       string                `json:"baseUrl"`
	Provider      string                `json:"provider"`
	Draining      bool                  `json:"draining"`
	Capacity      supervisorv1.Capacity `json:"capacity"`
	MemoryUsedMiB int64                 `json:"memoryUsedMib,omitempty"`
	MemoryCapMiB  int64                 `json:"memoryCapMib,omitempty"`
	LastHeartbeat time.Time             `json:"lastHeartbeat"`
}

// HostRegistry maintains the live in-memory view of fixed-container harness-supervisor hosts
// reporting real-time slot occupancy and memory headroom.
type HostRegistry struct {
	clk   clock.Clock
	mu    sync.RWMutex
	hosts map[string]HostNode
}

// NewHostRegistry creates a HostRegistry.
func NewHostRegistry(clk clock.Clock) *HostRegistry {
	if clk == nil {
		clk = clock.Real()
	}
	return &HostRegistry{
		clk:   clk,
		hosts: make(map[string]HostNode),
	}
}

// Register registers or updates a fixed-container host.
func (r *HostRegistry) Register(hostID, baseURL, provider string, cap supervisorv1.Capacity) HostNode {
	hostID = strings.TrimSpace(hostID)
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if provider == "" {
		provider = store.ProviderSandboxSlot
	}
	now := r.clk.Now().UTC()

	r.mu.Lock()
	defer r.mu.Unlock()
	cur := r.hosts[hostID]
	cur.HostID = hostID
	cur.BaseURL = baseURL
	cur.Provider = provider
	cur.Draining = cap.Draining
	if cap.SlotsTotal > 0 || cap.SlotsWarm > 0 || cap.SlotsUsed > 0 {
		cur.Capacity = cap
	}
	cur.LastHeartbeat = now
	r.hosts[hostID] = cur
	return cur
}

// Heartbeat updates real-time slot occupancy and memory usage for a host.
func (r *HostRegistry) Heartbeat(hostID, baseURL string, cap supervisorv1.Capacity, memUsedMiB, memCapMiB int64) HostNode {
	hostID = strings.TrimSpace(hostID)
	now := r.clk.Now().UTC()

	r.mu.Lock()
	defer r.mu.Unlock()
	cur := r.hosts[hostID]
	cur.HostID = hostID
	if baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/"); baseURL != "" {
		cur.BaseURL = baseURL
	}
	if cur.Provider == "" {
		cur.Provider = store.ProviderSandboxSlot
	}
	cur.Draining = cap.Draining
	cur.Capacity = cap
	if memUsedMiB > 0 {
		cur.MemoryUsedMiB = memUsedMiB
	}
	if memCapMiB > 0 {
		cur.MemoryCapMiB = memCapMiB
	}
	cur.LastHeartbeat = now
	r.hosts[hostID] = cur
	return cur
}

// SetDraining marks a host draining (excluded from new slot placements).
func (r *HostRegistry) SetDraining(hostID string, draining bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cur, ok := r.hosts[hostID]; ok {
		cur.Draining = draining
		cur.Capacity.Draining = draining
		r.hosts[hostID] = cur
	}
}

// Get fetches one host by ID.
func (r *HostRegistry) Get(hostID string) (HostNode, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, ok := r.hosts[hostID]
	return h, ok
}

// List returns all registered hosts sorted by HostID.
func (r *HostRegistry) List() []HostNode {
	r.mu.RLock()
	out := make([]HostNode, 0, len(r.hosts))
	for _, h := range r.hosts {
		out = append(out, h)
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].HostID < out[j].HostID })
	return out
}
