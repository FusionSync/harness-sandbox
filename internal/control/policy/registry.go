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
	Label       string   `json:"label,omitempty"`
	Description string   `json:"description,omitempty"`
	Conditions  []string `json:"conditions,omitempty"` // e.g. ["paths", "readonly", "session_id"]
}

// DomainCapabilities bundles all registered capability definitions for one domain.
type DomainCapabilities struct {
	Domain       string                 `json:"domain"`
	Description  string                 `json:"description,omitempty"`
	Capabilities []CapabilityDefinition `json:"capabilities"`
}

// Registry is the pure, domain-agnostic Policy Capability and Module Handler Registry.
// NewRegistry starts completely empty; built-in Go modules, pluggable extensions, and
// external runtime plugins each register their own domain definitions (and optional
// in-process DomainHandler callbacks) into the registry.
type Registry struct {
	mu       sync.RWMutex
	domains  map[string]DomainCapabilities
	handlers map[string]DomainHandler
}

// NewRegistry creates an empty Registry with zero hardcoded business domains.
func NewRegistry() *Registry {
	return &Registry{
		domains:  make(map[string]DomainCapabilities),
		handlers: make(map[string]DomainHandler),
	}
}

// RegisterCapability idempotently registers or extends a capability domain dictionary.
// If an in-process DomainHandler is already registered for the domain, it is preserved.
func (r *Registry) RegisterCapability(dc DomainCapabilities) error {
	return r.upsertDomain(dc, nil, false)
}

// Register is an alias for RegisterCapability for compatibility with external callers.
func (r *Registry) Register(dc DomainCapabilities) error {
	return r.RegisterCapability(dc)
}

// RegisterModule idempotently registers a capability domain dictionary together with
// its in-process Go DomainHandler callbacks.
func (r *Registry) RegisterModule(dc DomainCapabilities, handler DomainHandler) error {
	return r.upsertDomain(dc, handler, true)
}

func (r *Registry) upsertDomain(dc DomainCapabilities, handler DomainHandler, setHandler bool) error {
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
		if len(c.Conditions) > 0 {
			c.Conditions = append([]string(nil), c.Conditions...)
		}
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
	if setHandler {
		if handler != nil {
			r.handlers[dc.Domain] = handler
		} else {
			delete(r.handlers, dc.Domain)
		}
	}
	return nil
}

// Handler returns the registered Go DomainHandler for domain, or nil when the domain
// uses the generic base evaluator (e.g., dynamically registered external plugins).
func (r *Registry) Handler(domain string) DomainHandler {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.handlers[strings.TrimSpace(domain)]
}

// Has reports whether domain is registered in the capability catalog.
func (r *Registry) Has(domain string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.domains[strings.TrimSpace(domain)]
	return ok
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
