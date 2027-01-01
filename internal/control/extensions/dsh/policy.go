package dsh

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/google/uuid"

	ctli18n "github.com/harness-sandbox/harness-sandbox/internal/control/i18n"
	"github.com/harness-sandbox/harness-sandbox/internal/control/policy"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
)

//go:embed locales/*.json
var localeFS embed.FS

// PolicyDomain and canonical DSH Gatekeeper PEP action identifiers.
const (
	PolicyDomain = "dsh"

	ActionAll               = "*"
	ActionRouteAPISession   = "route:api/session/*"
	ActionRouteTerminal     = "route:terminal/*"
	ActionSidebarFilesRead  = "route:sidebar/files/read"
	ActionSidebarFilesWrite = "route:sidebar/files/write"
	ActionSidebarGit        = "route:sidebar/git"
)

// PolicyCapabilities returns the capability catalog owned by the DSH extension.
func PolicyCapabilities() policy.DomainCapabilities {
	return policy.DomainCapabilities{
		Domain:      PolicyDomain,
		Description: "Fine-grained DSH Gatekeeper PEP routes and workspace capabilities",
		Capabilities: []policy.CapabilityDefinition{
			{Action: ActionAll, Label: "Full DSH Access", Description: "Full DSH application access", Conditions: []string{"paths", "readonly", "session_id"}},
			{Action: ActionRouteAPISession, Label: "Agent Session APIs", Description: "Access DSH agent session APIs", Conditions: []string{"session_id", "readonly"}},
			{Action: ActionRouteTerminal, Label: "Interactive Terminals", Description: "Open and interact with DSH PTY terminals", Conditions: []string{"paths"}},
			{Action: ActionSidebarFilesRead, Label: "Read Workspace Files", Description: "Read workspace files via sidebar", Conditions: []string{"paths", "readonly"}},
			{Action: ActionSidebarFilesWrite, Label: "Write Workspace Files", Description: "Write or modify workspace files via sidebar", Conditions: []string{"paths"}},
			{Action: ActionSidebarGit, Label: "Workspace Git Access", Description: "Access sidebar Git status and operations", Conditions: []string{"paths", "readonly"}},
		},
	}
}

// RegisterI18n loads the DSH extension's embedded English and Simplified Chinese
// capability labels and descriptions into catalog (or DefaultCatalog when nil).
func RegisterI18n(catalog *ctli18n.Catalog) error {
	if catalog == nil {
		catalog = ctli18n.DefaultCatalog()
	}
	return catalog.RegisterLocaleFS(localeFS, map[string]string{
		ctli18n.LocaleEn:   "locales/en.json",
		ctli18n.LocaleZhCN: "locales/zh-CN.json",
	})
}

// RegisterPolicy registers the "dsh" capability catalog and dshDomainHandler callbacks
// into the domain-agnostic policy.Engine.
func RegisterPolicy(engine *policy.Engine) error {
	if engine == nil {
		return nil
	}
	return engine.RegisterModule(PolicyCapabilities(), NewDomainHandler())
}

type dshDomainHandler struct {
	policy.BaseDomainHandler
}

// NewDomainHandler constructs the DSH extension's policy.DomainHandler.
func NewDomainHandler() policy.DomainHandler {
	return &dshDomainHandler{}
}

// ValidateRule enforces valid DSH route actions, resource types, and safe condition schemas.
func (h *dshDomainHandler) ValidateRule(_ context.Context, rule *store.PolicyRule) error {
	act := strings.TrimSpace(rule.Action)
	if err := validateDSHAction(act); err != nil {
		return fmt.Errorf("%w: %v", policy.ErrInvalidRule, err)
	}
	if rule.ResourceType != store.PolicyResourceNode && rule.ResourceType != store.PolicyResourceAny {
		return fmt.Errorf("%w: dsh policy rules must target resource_type 'node' or '*'", policy.ErrInvalidRule)
	}
	if len(rule.Conditions) > 0 {
		var raw map[string]any
		if err := json.Unmarshal(rule.Conditions, &raw); err != nil {
			return fmt.Errorf("%w: invalid dsh conditions JSON", policy.ErrInvalidRule)
		}
		if err := validateDSHConditions(raw); err != nil {
			return fmt.Errorf("%w: %v", policy.ErrInvalidRule, err)
		}
	}
	return nil
}

// Evaluate delegates standard priority ACL (admin > external > owner, Deny-Overrides,
// expiration, condition intersection) to next(ctx, req), handles same-owner implicit
// DSH route access, and enforces optional runtime path/readonly/session conditions.
func (h *dshDomainHandler) Evaluate(ctx context.Context, req policy.EvalRequest, next policy.EvalFunc) (policy.EvalDecision, error) {
	dec, err := next(ctx, req)
	if err != nil {
		return policy.EvalDecision{}, err
	}
	if dec.ExplicitDeny {
		return dec, nil
	}

	isOwner := req.OwnerID != uuid.Nil && req.OwnerID == req.SubjectID
	if !dec.Allowed {
		if isOwner && dec.Reason == "default_deny" {
			return policy.EvalDecision{
				Allowed: true,
				IsOwner: true,
				Reason:  "owner_default_allow",
			}, nil
		}
		return dec, nil
	}

	// Enforce optional runtime DSH route/workspace context checks against intersected conditions.
	if len(req.Context) > 0 {
		if reason := checkDSHRuntimeContext(req.Context, dec.Conditions); reason != "" {
			return policy.EvalDecision{
				Allowed:       false,
				IsOwner:       dec.IsOwner,
				Reason:        reason,
				MatchedSource: dec.MatchedSource,
				Conditions:    dec.Conditions,
			}, nil
		}
	}
	return dec, nil
}

// EnrichTicket attaches DSH Gatekeeper PEP route scopes and constraints before Ed25519 signing.
func (h *dshDomainHandler) EnrichTicket(_ context.Context, req policy.TicketRequest, _ policy.EvalDecision, claims map[string]any) error {
	allowedRoutes := make([]string, 0, len(req.Allow))
	for _, act := range req.Allow {
		if act == ActionAll {
			allowedRoutes = append(allowedRoutes, "*")
		} else if strings.HasPrefix(act, "route:") {
			allowedRoutes = append(allowedRoutes, strings.TrimPrefix(act, "route:"))
		}
	}
	sort.Strings(allowedRoutes)

	deniedRoutes := make([]string, 0, len(req.Deny))
	for _, act := range req.Deny {
		if act == ActionAll {
			deniedRoutes = append(deniedRoutes, "*")
		} else if strings.HasPrefix(act, "route:") {
			deniedRoutes = append(deniedRoutes, strings.TrimPrefix(act, "route:"))
		}
	}
	sort.Strings(deniedRoutes)

	role := "guest"
	if req.IsOwner {
		role = "owner"
	}
	scope := "restricted"
	if req.IsOwner && len(deniedRoutes) == 0 {
		scope = "full"
	}

	claims["pep"] = "dsh-gatekeeper"
	claims["protocol"] = "harness.dsh.v2"
	claims["role"] = role
	claims["scope"] = scope
	claims["allowed_routes"] = allowedRoutes
	if len(deniedRoutes) > 0 {
		claims["denied_routes"] = deniedRoutes
	}
	if len(req.Conditions.Paths) > 0 {
		claims["allowed_paths"] = append([]string(nil), req.Conditions.Paths...)
	}
	if req.Conditions.ReadOnly != nil {
		claims["readonly"] = *req.Conditions.ReadOnly
	}
	return nil
}

func validateDSHAction(action string) error {
	if action == ActionAll {
		return nil
	}
	if !strings.HasPrefix(action, "route:") {
		return fmt.Errorf("dsh action %q must be '*' or start with 'route:'", action)
	}
	route := strings.TrimPrefix(action, "route:")
	if route == "" || strings.ContainsAny(route, " \t\r\n\x00\\") {
		return fmt.Errorf("dsh route action %q contains empty or illegal characters", action)
	}
	for _, seg := range strings.Split(route, "/") {
		if seg == ".." {
			return fmt.Errorf("dsh route action %q cannot contain path traversal '..'", action)
		}
	}
	return nil
}

func validateDSHConditions(raw map[string]any) error {
	for k, v := range raw {
		switch k {
		case "paths":
			arr, ok := v.([]any)
			if !ok {
				return fmt.Errorf("condition 'paths' must be an array of path prefixes")
			}
			for _, item := range arr {
				s, ok := item.(string)
				if !ok || strings.TrimSpace(s) == "" {
					return fmt.Errorf("condition 'paths' entries must be non-empty strings")
				}
				if strings.Contains(s, "\x00") || strings.Contains(s, "\\") {
					return fmt.Errorf("condition path %q contains illegal characters", s)
				}
				for _, seg := range strings.Split(s, "/") {
					if seg == ".." {
						return fmt.Errorf("condition path %q cannot contain '..' traversal", s)
					}
				}
			}
		case "readonly":
			if _, ok := v.(bool); !ok {
				return fmt.Errorf("condition 'readonly' must be a boolean")
			}
		case "session_id":
			s, ok := v.(string)
			if !ok || strings.TrimSpace(s) == "" || strings.ContainsAny(s, " \t\r\n") {
				return fmt.Errorf("condition 'session_id' must be a non-empty identifier without whitespace")
			}
		case "session_ids":
			arr, ok := v.([]any)
			if !ok {
				return fmt.Errorf("condition 'session_ids' must be an array of session identifiers")
			}
			for _, item := range arr {
				s, ok := item.(string)
				if !ok || strings.TrimSpace(s) == "" || strings.ContainsAny(s, " \t\r\n") {
					return fmt.Errorf("condition 'session_ids' entries must be non-empty identifiers")
				}
			}
		default:
			return fmt.Errorf("unsupported dsh condition key %q (allowed: paths, readonly, session_id, session_ids)", k)
		}
	}
	return nil
}

func checkDSHRuntimeContext(reqCtx map[string]any, cond policy.Conditions) string {
	if cond.ReadOnly != nil && *cond.ReadOnly {
		if w, ok := reqCtx["write"].(bool); ok && w {
			return "readonly_violation"
		}
	}
	if len(cond.Paths) > 0 {
		if rawPath, ok := reqCtx["path"].(string); ok && strings.TrimSpace(rawPath) != "" {
			cleanTarget := path.Clean("/" + strings.TrimSpace(rawPath))
			matched := false
			for _, allowed := range cond.Paths {
				cleanAllowed := path.Clean("/" + strings.TrimSpace(allowed))
				if cleanAllowed == "/" || cleanTarget == cleanAllowed || strings.HasPrefix(cleanTarget, cleanAllowed+"/") {
					matched = true
					break
				}
			}
			if !matched {
				return "path_out_of_scope"
			}
		}
	}
	if reqSID, ok := reqCtx["session_id"].(string); ok && strings.TrimSpace(reqSID) != "" {
		reqSID = strings.TrimSpace(reqSID)
		allowedSessions := make(map[string]struct{})
		if strings.TrimSpace(cond.SessionID) != "" {
			allowedSessions[strings.TrimSpace(cond.SessionID)] = struct{}{}
		}
		for _, s := range cond.SessionIDs {
			if s = strings.TrimSpace(s); s != "" {
				allowedSessions[s] = struct{}{}
			}
		}
		if len(allowedSessions) > 0 {
			if _, ok := allowedSessions[reqSID]; !ok {
				return "session_out_of_scope"
			}
		}
	}
	return ""
}
