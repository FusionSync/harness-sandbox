package policy

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

// CapabilityDefinition describes one registerable permission action inside a domain.
type CapabilityDefinition struct {
	Action      string   `json:"action"`
	Description string   `json:"description,omitempty"`
	Conditions  []string `json:"conditions,omitempty"` // e.g. ["paths", "readonly", "session_id"]
}

// DomainCapabilities bundles all registered capability definitions for one domain.
type DomainCapabilities struct {
	Domain       string                 `json:"domain"`
	Description  string                 `json:"description,omitempty"`
	Capabilities []CapabilityDefinition `json:"capabilities"`
}

// Registry is the extensible Policy Capability Registry.
// Pre-registers built-in `mesh`, `compute`, and `dsh` domains and allows runtime
// dynamic registration of new domains/capabilities for plugins and apps.
type Registry struct {
	mu      sync.RWMutex
	domains map[string]DomainCapabilities
}

// NewRegistry creates a Registry pre-populated with `mesh`, `compute`, and `dsh`.
func NewRegistry() *Registry {
	r := &Registry{
		domains: make(map[string]DomainCapabilities),
	}
	_ = r.Register(DomainCapabilities{
		Domain:      "mesh",
		Description: "DeviceNet peer-to-peer and relayed mesh networking",
		Capabilities: []CapabilityDefinition{
			{Action: "*", Description: "All mesh networking actions"},
			{Action: "connect", Description: "Establish DeviceNet connection and signal peer"},
			{Action: "signal", Description: "Exchange signaling envelopes with peer"},
			{Action: "relay", Description: "Use circuit relay / TURN toward peer"},
		},
	})
	_ = r.Register(DomainCapabilities{
		Domain:      "compute",
		Description: "Isolated instance lifecycle, Click-to-Wake, and data-plane proxy",
		Capabilities: []CapabilityDefinition{
			{Action: "*", Description: "All compute instance actions"},
			{Action: "wake", Description: "Trigger Click-to-Wake on a suspended instance"},
			{Action: "lifecycle", Description: "Start, suspend, stop, or delete an instance"},
			{Action: "proxy", Description: "Access instance HTTP/WS data-plane proxy"},
		},
	})
	_ = r.Register(DomainCapabilities{
		Domain:      "dsh",
		Description: "Fine-grained DSH Gatekeeper PEP routes and workspace capabilities",
		Capabilities: []CapabilityDefinition{
			{Action: "*", Description: "Full DSH application access", Conditions: []string{"paths", "readonly", "session_id"}},
			{Action: "route:api/session/*", Description: "Access DSH agent session APIs", Conditions: []string{"session_id", "readonly"}},
			{Action: "route:terminal/*", Description: "Open and interact with DSH PTY terminals", Conditions: []string{"paths"}},
			{Action: "route:sidebar/files/read", Description: "Read workspace files via sidebar", Conditions: []string{"paths", "readonly"}},
			{Action: "route:sidebar/files/write", Description: "Write or modify workspace files via sidebar", Conditions: []string{"paths"}},
			{Action: "route:sidebar/git", Description: "Access sidebar Git status and operations", Conditions: []string{"paths", "readonly"}},
		},
	})
	return r
}

// Register dynamically registers or extends a domain and its capability dictionary.
func (r *Registry) Register(dc DomainCapabilities) error {
	dc.Domain = strings.TrimSpace(dc.Domain)
	if dc.Domain == "" || dc.Domain == "*" {
		return errors.New("policy: domain must be a non-empty name (not '*')")
	}
	if len(dc.Capabilities) == 0 {
		return errors.New("policy: at least one capability definition is required")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	existing, exists := r.domains[dc.Domain]
	capMap := make(map[string]CapabilityDefinition)
	if exists {
		for _, c := range existing.Capabilities {
			capMap[c.Action] = c
		}
		if dc.Description == "" {
			dc.Description = existing.Description
		}
	}
	for _, c := range dc.Capabilities {
		action := strings.TrimSpace(c.Action)
		if action == "" {
			return errors.New("policy: capability action cannot be empty")
		}
		c.Action = action
		capMap[action] = c
	}

	merged := make([]CapabilityDefinition, 0, len(capMap))
	for _, c := range capMap {
		merged = append(merged, c)
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].Action < merged[j].Action })

	r.domains[dc.Domain] = DomainCapabilities{
		Domain:       dc.Domain,
		Description:  dc.Description,
		Capabilities: merged,
	}
	return nil
}

// List returns all registered domain capability dictionaries sorted by domain name.
func (r *Registry) List() []DomainCapabilities {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]DomainCapabilities, 0, len(r.domains))
	for _, dc := range r.domains {
		cp := dc
		cp.Capabilities = append([]CapabilityDefinition(nil), dc.Capabilities...)
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Domain < out[j].Domain })
	return out
}

// Get returns a single domain's capability definitions.
func (r *Registry) Get(domain string) (DomainCapabilities, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	dc, ok := r.domains[strings.TrimSpace(domain)]
	if !ok {
		return DomainCapabilities{}, false
	}
	dc.Capabilities = append([]CapabilityDefinition(nil), dc.Capabilities...)
	return dc, true
}

// ActionMatches checks whether a rule's action pattern matches a requested action.
// Supports exact match, "*", and trailing-wildcard prefix patterns such as "route:terminal/*".
func ActionMatches(pattern, requested string) bool {
	if pattern == "*" || pattern == requested {
		return true
	}
	if strings.HasSuffix(pattern, "/*") {
		prefix := strings.TrimSuffix(pattern, "*")
		return strings.HasPrefix(requested, prefix) || requested == strings.TrimSuffix(prefix, "/")
	}
	if strings.HasSuffix(pattern, "*") {
		prefix := strings.TrimSuffix(pattern, "*")
		return strings.HasPrefix(requested, prefix)
	}
	return false
}
