package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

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
		if req.ResourceID == "*" || req.ResourceType == "*" {
			writeErr(c, http.StatusForbidden, "forbidden", "only admin can create wildcard resource policies")
			return
		}
		resUUID, err := uuid.Parse(req.ResourceID)
		if err != nil {
			writeErr(c, http.StatusBadRequest, "bad_request", "resourceId must be a valid UUID")
			return
		}
		switch req.ResourceType {
		case store.PolicyResourceNode:
			nv, err := s.deps.Mesh.GetNode(c.Request.Context(), p, resUUID)
			if err != nil || nv.OwnerID != p.UserID {
				writeErr(c, http.StatusForbidden, "forbidden", "caller does not own target node")
				return
			}
		case store.PolicyResourceInstance:
			iv, err := s.deps.Instances.Get(c.Request.Context(), p, resUUID)
			if err != nil || iv.OwnerID != p.UserID {
				writeErr(c, http.StatusForbidden, "forbidden", "caller does not own target instance")
				return
			}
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
			writeErr(c, http.StatusForbidden, "forbidden", policy.ErrSourcePriorityError.Error())
			return
		}
		if existing.CreatedBy == nil || *existing.CreatedBy != p.UserID {
			writeErr(c, http.StatusForbidden, "forbidden", "cannot delete another user's policy rule")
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
	c.JSON(http.StatusOK, gin.H{
		"domains": s.deps.Policy.Registry().List(),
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
	Domain     string `json:"domain"`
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
		strings.TrimSpace(req.Domain),
		strings.TrimSpace(req.SessionID),
		ttl,
	)
	if err != nil {
		writeErr(c, http.StatusForbidden, "forbidden", err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"ticket":    tok,
		"publicKey": s.deps.Policy.Signer().PublicKeyBase64(),
		"claims":    claims,
	})
}
