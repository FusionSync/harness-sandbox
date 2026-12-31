package grant

import "strings"

// AllAtomicCapabilities lists the 7 atomic capabilities in canonical order.
var AllAtomicCapabilities = []string{
	CapConnect,
	CapSessionRead,
	CapSessionWrite,
	CapFilesRead,
	CapFilesWrite,
	CapTerminalExec,
	CapSettingsAdmin,
}

// PresetDefinition describes one of the 4 built-in one-click permission presets.
type PresetDefinition struct {
	Preset        Preset   `json:"preset"`
	Role          Role     `json:"role"`
	Capabilities  []string `json:"capabilities"`
	AllowTerminal bool     `json:"allowTerminal"`
	Description   string   `json:"description"`
}

var presetCatalog = map[Preset]PresetDefinition{
	PresetViewer: {
		Preset:        PresetViewer,
		Role:          RoleGuest,
		Capabilities:  []string{CapConnect, CapSessionRead, CapFilesRead},
		AllowTerminal: false,
		Description:   "Read-only observer: connect, view sessions and read files; terminal and writes disabled.",
	},
	PresetCollaborator: {
		Preset:        PresetCollaborator,
		Role:          RoleGuest,
		Capabilities:  []string{CapConnect, CapSessionRead, CapSessionWrite, CapFilesRead, CapFilesWrite},
		AllowTerminal: false,
		Description:   "Pair collaborator: read/write sessions and files; terminal disabled by default.",
	},
	PresetAgentLocked: {
		Preset:        PresetAgentLocked,
		Role:          RoleAppLocked,
		Capabilities:  []string{CapConnect, CapSessionRead, CapSessionWrite, CapFilesRead, CapFilesWrite},
		AllowTerminal: false,
		Description:   "Autonomous agent locked to scoped sessions/roots; terminal and settings strictly denied.",
	},
	PresetOwner: {
		Preset:        PresetOwner,
		Role:          RoleOwner,
		Capabilities:  append([]string(nil), AllAtomicCapabilities...),
		AllowTerminal: true,
		Description:   "Full device owner privileges including terminal execution and settings administration.",
	},
}

// LookupPreset returns the PresetDefinition for p.
func LookupPreset(p Preset) (PresetDefinition, bool) {
	def, ok := presetCatalog[p]
	if !ok {
		return PresetDefinition{}, false
	}
	def.Capabilities = append([]string(nil), def.Capabilities...)
	return def, true
}

// AllPresets returns all 4 built-in presets in ascending privilege order.
func AllPresets() []PresetDefinition {
	order := []Preset{PresetViewer, PresetCollaborator, PresetAgentLocked, PresetOwner}
	out := make([]PresetDefinition, 0, len(order))
	for _, p := range order {
		if def, ok := LookupPreset(p); ok {
			out = append(out, def)
		}
	}
	return out
}

// ResolvePresetForRole maps a legacy Role to its canonical default Preset when Preset is unset.
func ResolvePresetForRole(r Role) Preset {
	switch r {
	case RoleOwner:
		return PresetOwner
	case RoleAppLocked:
		return PresetAgentLocked
	default:
		return PresetCollaborator
	}
}

// ResolveEffectivePolicy computes the effective preset, role, capabilities, and
// allowTerminal flag while enforcing two security invariants:
//  1. Non-owner defaults to allowTerminal=false.
//  2. Monotonic non-amplification: when both preset and requested capabilities are
//     provided, the result is strictly narrowed (intersection with the preset ceiling).
func ResolveEffectivePolicy(preset Preset, role Role, requestedCaps []string, scopes []string, explicitAllowTerm *bool) (Preset, Role, []string, bool) {
	if preset == "" {
		preset = ResolvePresetForRole(role)
	}
	def, ok := LookupPreset(preset)
	if !ok {
		def = presetCatalog[PresetViewer]
		preset = PresetViewer
	}
	effectiveRole := role
	if effectiveRole == "" {
		effectiveRole = def.Role
	}
	// Preset ceiling prevents role escalation above preset's Gatekeeper role.
	if preset == PresetViewer || preset == PresetCollaborator {
		if effectiveRole == RoleOwner {
			effectiveRole = RoleGuest
		}
	}
	if preset == PresetAgentLocked {
		effectiveRole = RoleAppLocked
	}

	ceiling := make(map[string]struct{}, len(def.Capabilities))
	for _, c := range def.Capabilities {
		ceiling[c] = struct{}{}
	}

	// Start with preset ceiling; if requestedCaps is non-empty, intersect (monotonic narrowing).
	var caps []string
	if len(requestedCaps) == 0 {
		caps = append([]string(nil), def.Capabilities...)
	} else {
		seen := make(map[string]struct{}, len(requestedCaps))
		for _, raw := range requestedCaps {
			c := strings.TrimSpace(raw)
			if c == "" {
				continue
			}
			if _, allowed := ceiling[c]; !allowed {
				continue
			}
			if _, dup := seen[c]; dup {
				continue
			}
			seen[c] = struct{}{}
			caps = append(caps, c)
		}
	}

	_, _, scopeAllowTerm := parseScopes(scopes, effectiveRole)
	allowTerm := def.AllowTerminal
	// Non-owner defaults to allowTerminal=false unless explicitly opted in AND allowed by ceiling.
	if effectiveRole != RoleOwner {
		allowTerm = false
		if explicitAllowTerm != nil && *explicitAllowTerm {
			if _, ok := ceiling[CapTerminalExec]; ok {
				allowTerm = true
			}
		} else if scopeAllowTerm {
			if _, ok := ceiling[CapTerminalExec]; ok {
				allowTerm = true
			}
		}
	} else {
		if explicitAllowTerm != nil {
			allowTerm = *explicitAllowTerm
		} else if hasExplicitTerminalDeny(scopes) {
			allowTerm = false
		}
	}

	if !allowTerm {
		caps = removeString(caps, CapTerminalExec)
	}
	return preset, effectiveRole, caps, allowTerm
}

func hasExplicitTerminalDeny(scopes []string) bool {
	for _, sc := range scopes {
		sc = strings.TrimSpace(sc)
		if sc == "allowTerminal:false" || sc == "terminal:deny" {
			return true
		}
	}
	return false
}

func removeString(list []string, target string) []string {
	if len(list) == 0 {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, s := range list {
		if s != target {
			out = append(out, s)
		}
	}
	return out
}

// MatchProtocol reports whether requestedProto is allowed by allowedPatterns
// (empty allowedPatterns means no restriction; supports prefix wildcards like "custom.*").
func MatchProtocol(allowedPatterns []string, requestedProto string) bool {
	if requestedProto == "" || len(allowedPatterns) == 0 {
		return true
	}
	req := strings.TrimSpace(requestedProto)
	for _, pat := range allowedPatterns {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		if pat == "*" || pat == req {
			return true
		}
		if strings.HasSuffix(pat, ".*") {
			prefix := strings.TrimSuffix(pat, "*")
			if strings.HasPrefix(req, prefix) {
				return true
			}
		}
	}
	return false
}

// ResourceSupportsProtocol verifies that if resource advertises capabilities,
// requestedProto is present (or wildcard-matched).
func ResourceSupportsProtocol(resourceCaps []string, requestedProto string) bool {
	if requestedProto == "" || len(resourceCaps) == 0 {
		return true
	}
	return MatchProtocol(resourceCaps, requestedProto)
}
