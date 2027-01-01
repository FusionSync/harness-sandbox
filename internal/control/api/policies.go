package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	ctli18n "github.com/harness-sandbox/harness-sandbox/internal/control/i18n"
	"github.com/harness-sandbox/harness-sandbox/internal/control/policy"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
)

// -----------------------------------------------------------------------------
// 7. Extensible Policy Center (/v1/policies & /v1/policy/*)
// -----------------------------------------------------------------------------

func (s *Server) handleListPolicies(c *gin.Context) {
	p := mustPrincipal(c)
	f := policy.ListFilter{
		Domain:       strings.TrimSpace(c.Query("domain")),
		Source:       strings.TrimSpace(c.Query("source")),
		SubjectID:    strings.TrimSpace(c.Query("subject_id")),
		ResourceType: strings.TrimSpace(c.Query("resource_type")),
		ResourceID:   strings.TrimSpace(c.Query("resource_id")),
	}
	rules, err := s.deps.Policy.List(c.Request.Context(), f)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	if !p.IsAdmin() {
		filtered := make([]store.PolicyRule, 0, len(rules))
		uidStr := p.UserID.String()
		for _, r := range rules {
			if r.SubjectID == uidStr || (r.CreatedBy != nil && *r.CreatedBy == p.UserID) {
				filtered = append(filtered, r)
			}
		}
		rules = filtered
	}
	c.JSON(http.StatusOK, gin.H{"policies": rules})
}

type upsertPolicyRequest struct {
	Source       string         `json:"source" validate:"omitempty,oneof=admin external owner"`
	Domain       string         `json:"domain" validate:"required,min=1,max=64"`
	SubjectType  string         `json:"subjectType" validate:"required,oneof=user any"`
	SubjectID    string         `json:"subjectId" validate:"required,min=1,max=128"`
	ResourceType string         `json:"resourceType" validate:"required,oneof=node instance *"`
	ResourceID   string         `json:"resourceId" validate:"required,min=1,max=128"`
	Action       string         `json:"action" validate:"required,min=1,max=128"`
	Effect       string         `json:"effect" validate:"required,oneof=allow deny"`
	Conditions   map[string]any `json:"conditions"`
	ExpiresAt    *time.Time     `json:"expiresAt"`
	Extra        map[string]any `json:"extra"`
}

func (s *Server) handleUpsertPolicy(c *gin.Context) {
	p := mustPrincipal(c)
	var req upsertPolicyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.validate.Struct(req); err != nil {
		writeErr(c, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	src := req.Source
	if src == "" {
		src = callerMaxPolicySource(p)
	}

	// Non-admin callers creating owner rules must own the specific target node or instance.
	if !p.IsAdmin() {
		if !s.verifyOwnerPolicyResource(c, p, req.ResourceType, req.ResourceID) {
			return
		}
	}

	rule, err := s.deps.Policy.Upsert(c.Request.Context(), p.UserID, callerMaxPolicySource(p), policy.UpsertInput{
		Source:       src,
		Domain:       req.Domain,
		SubjectType:  req.SubjectType,
		SubjectID:    req.SubjectID,
		ResourceType: req.ResourceType,
		ResourceID:   req.ResourceID,
		Action:       req.Action,
		Effect:       req.Effect,
		Conditions:   req.Conditions,
		ExpiresAt:    req.ExpiresAt,
		Extra:        req.Extra,
	})
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, rule)
}

type nullableTime struct {
	Set   bool
	Value *time.Time
}

func (nt *nullableTime) UnmarshalJSON(data []byte) error {
	nt.Set = true
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte(`""`)) {
		nt.Value = nil
		return nil
	}
	var t time.Time
	if err := json.Unmarshal(trimmed, &t); err != nil {
		return err
	}
	nt.Value = &t
	return nil
}

type nullableJSONMap struct {
	Set   bool
	Value map[string]any
}

func (nm *nullableJSONMap) UnmarshalJSON(data []byte) error {
	nm.Set = true
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		nm.Value = nil
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return err
	}
	nm.Value = m
	return nil
}

type updatePolicyRequest struct {
	Source       *string         `json:"source" validate:"omitempty,oneof=admin external owner"`
	Domain       *string         `json:"domain" validate:"omitempty,min=1,max=64"`
	SubjectType  *string         `json:"subjectType" validate:"omitempty,oneof=user any"`
	SubjectID    *string         `json:"subjectId" validate:"omitempty,min=1,max=128"`
	ResourceType *string         `json:"resourceType" validate:"omitempty,oneof=node instance *"`
	ResourceID   *string         `json:"resourceId" validate:"omitempty,min=1,max=128"`
	Action       *string         `json:"action" validate:"omitempty,min=1,max=128"`
	Effect       *string         `json:"effect" validate:"omitempty,oneof=allow deny"`
	Conditions   nullableJSONMap `json:"conditions"`
	ExpiresAt    nullableTime    `json:"expiresAt"`
	Extra        nullableJSONMap `json:"extra"`
}

func (s *Server) verifyOwnerPolicyResource(c *gin.Context, p auth.Principal, resourceType, resourceID string) bool {
	if p.IsAdmin() {
		return true
	}
	if resourceID == "*" || resourceType == "*" {
		writeLocalizedErr(c, http.StatusForbidden, "forbidden", "err.policy_wildcard_admin_only", nil, "only admin can modify wildcard resource policies")
		return false
	}
	resUUID, err := uuid.Parse(resourceID)
	if err != nil {
		writeLocalizedErr(c, http.StatusBadRequest, "bad_request", "err.invalid_uuid", map[string]any{"Param": "resourceId"}, "resourceId must be a valid UUID")
		return false
	}
	switch resourceType {
	case store.PolicyResourceNode:
		nv, err := s.deps.Mesh.GetNode(c.Request.Context(), p, resUUID)
		if err != nil || nv.OwnerID != p.UserID {
			writeLocalizedErr(c, http.StatusForbidden, "forbidden", "err.policy_owner_node_required", nil, "caller does not own target node")
			return false
		}
	case store.PolicyResourceInstance:
		iv, err := s.deps.Instances.Get(c.Request.Context(), p, resUUID)
		if err != nil || iv.OwnerID != p.UserID {
			writeLocalizedErr(c, http.StatusForbidden, "forbidden", "err.policy_owner_instance_required", nil, "caller does not own target instance")
			return false
		}
	default:
		writeLocalizedErr(c, http.StatusForbidden, "forbidden", "err.forbidden", nil, "unsupported resourceType for non-admin caller")
		return false
	}
	return true
}

func (s *Server) handleUpdatePolicy(c *gin.Context) {
	p := mustPrincipal(c)
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	var req updatePolicyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.validate.Struct(req); err != nil {
		writeErr(c, http.StatusBadRequest, "validation_error", err.Error())
		return
	}

	existing, err := s.deps.Policy.Get(c.Request.Context(), id)
	if err != nil {
		mapDomainErr(c, err)
		return
	}

	callerMax := callerMaxPolicySource(p)
	if store.PolicySourceWeight(callerMax) < store.PolicySourceWeight(existing.Source) {
		writeLocalizedErr(c, http.StatusForbidden, "forbidden", "err.policy_source_priority", nil, policy.ErrSourcePriorityError.Error())
		return
	}
	if !p.IsAdmin() {
		if existing.CreatedBy == nil || *existing.CreatedBy != p.UserID {
			writeLocalizedErr(c, http.StatusForbidden, "forbidden", "err.policy_cannot_modify_other", nil, "cannot modify another user's policy rule")
			return
		}
		targetResType := existing.ResourceType
		if req.ResourceType != nil {
			targetResType = strings.TrimSpace(*req.ResourceType)
		}
		targetResID := existing.ResourceID
		if req.ResourceID != nil {
			targetResID = strings.TrimSpace(*req.ResourceID)
		}
		if !s.verifyOwnerPolicyResource(c, p, targetResType, targetResID) {
			return
		}
	}

	updated, err := s.deps.Policy.Update(c.Request.Context(), p.UserID, callerMax, id, policy.UpdateInput{
		Source:        req.Source,
		Domain:        req.Domain,
		SubjectType:   req.SubjectType,
		SubjectID:     req.SubjectID,
		ResourceType:  req.ResourceType,
		ResourceID:    req.ResourceID,
		Action:        req.Action,
		Effect:        req.Effect,
		Conditions:    req.Conditions.Value,
		SetConditions: req.Conditions.Set,
		ExpiresAt:     req.ExpiresAt.Value,
		SetExpiresAt:  req.ExpiresAt.Set,
		Extra:         req.Extra.Value,
		SetExtra:      req.Extra.Set,
	})
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, updated)
}

func (s *Server) handleDeletePolicy(c *gin.Context) {
	p := mustPrincipal(c)
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	if !p.IsAdmin() {
		existing, err := s.deps.Policy.Get(c.Request.Context(), id)
		if err != nil {
			mapDomainErr(c, err)
			return
		}
		if store.PolicySourceWeight(callerMaxPolicySource(p)) < store.PolicySourceWeight(existing.Source) {
			writeLocalizedErr(c, http.StatusForbidden, "forbidden", "err.policy_source_priority", nil, policy.ErrSourcePriorityError.Error())
			return
		}
		if existing.CreatedBy == nil || *existing.CreatedBy != p.UserID {
			writeLocalizedErr(c, http.StatusForbidden, "forbidden", "err.policy_cannot_delete_other", nil, "cannot delete another user's policy rule")
			return
		}
	}
	if err := s.deps.Policy.Delete(c.Request.Context(), id, callerMaxPolicySource(p)); err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) handleListCapabilities(c *gin.Context) {
	loc := ctli18n.FromContext(c)
	domains := s.deps.Policy.Registry().List()
	localized := make([]policy.DomainCapabilities, 0, len(domains))
	for _, dc := range domains {
		caps := make([]policy.CapabilityDefinition, 0, len(dc.Capabilities))
		for _, capDef := range dc.Capabilities {
			label, desc := loc.LocalizeCapability(dc.Domain, capDef.Action, capDef.Label, capDef.Description)
			capDef.Label = label
			capDef.Description = desc
			caps = append(caps, capDef)
		}
		dc.Description = loc.LocalizeDomainDescription(dc.Domain, dc.Description)
		dc.Capabilities = caps
		localized = append(localized, dc)
	}
	c.JSON(http.StatusOK, gin.H{
		"domains": localized,
	})
}

type registerCapabilitiesRequest struct {
	Domain       string                        `json:"domain" validate:"required,min=1,max=64"`
	Description  string                        `json:"description" validate:"max=256"`
	Capabilities []policy.CapabilityDefinition `json:"capabilities" validate:"required,min=1"`
}

func (s *Server) handleRegisterCapabilities(c *gin.Context) {
	var req registerCapabilitiesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.validate.Struct(req); err != nil {
		writeErr(c, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	if err := s.deps.Policy.Registry().Register(policy.DomainCapabilities{
		Domain:       req.Domain,
		Description:  req.Description,
		Capabilities: req.Capabilities,
	}); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	dc, _ := s.deps.Policy.Registry().Get(req.Domain)
	c.JSON(http.StatusOK, dc)
}

type policyTicketRequest struct {
	NodeID     string `json:"nodeId" validate:"required,uuid"`
	Domain     string `json:"domain" validate:"max=64"`
	SessionID  string `json:"sessionId"`
	TTLSeconds int    `json:"ttlSeconds"`
}

func (s *Server) handleIssuePolicyTicket(c *gin.Context) {
	p := mustPrincipal(c)
	var req policyTicketRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.validate.Struct(req); err != nil {
		writeErr(c, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	domain := strings.TrimSpace(req.Domain)
	if domain == "" || domain == "*" {
		writeLocalizedErr(c, http.StatusBadRequest, "validation_error", "err.policy_domain_required", nil, policy.ErrDomainRequired.Error())
		return
	}
	nodeID, _ := uuid.Parse(req.NodeID)
	node, err := s.deps.Mesh.ResolveNode(c.Request.Context(), nodeID.String())
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	ttl := time.Duration(req.TTLSeconds) * time.Second
	tok, claims, err := s.deps.Policy.IssueTicket(
		c.Request.Context(),
		p.UserID,
		node.ID,
		node.OwnerID,
		domain,
		strings.TrimSpace(req.SessionID),
		ttl,
	)
	if err != nil {
		if errors.Is(err, policy.ErrDomainRequired) || errors.Is(err, policy.ErrInvalidRule) {
			mapDomainErr(c, err)
			return
		}
		writeErr(c, http.StatusForbidden, "forbidden", err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"ticket":    tok,
		"publicKey": s.deps.Policy.Signer().PublicKeyBase64(),
		"claims":    claims,
	})
}
