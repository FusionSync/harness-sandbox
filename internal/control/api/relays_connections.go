package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/harness-sandbox/harness-sandbox/internal/control/ice"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
)

// -----------------------------------------------------------------------------
// 4. Relays (/v1/relays)
// -----------------------------------------------------------------------------

type relayView struct {
	ID            uuid.UUID      `json:"id"`
	Name          string         `json:"name"`
	Kind          string         `json:"kind"`
	Endpoint      string         `json:"endpoint"`
	Region        string         `json:"region"`
	HasAuthConfig bool           `json:"hasAuthConfig"`
	Weight        int            `json:"weight"`
	Enabled       bool           `json:"enabled"`
	Extra         map[string]any `json:"extra,omitempty"`
	CreatedAt     time.Time      `json:"createdAt"`
	UpdatedAt     time.Time      `json:"updatedAt"`
}

func toRelayView(r store.RelayEndpoint) relayView {
	return relayView{
		ID:            r.ID,
		Name:          r.Name,
		Kind:          r.Kind,
		Endpoint:      r.Endpoint,
		Region:        r.Region,
		HasAuthConfig: len(r.AuthConfig) > 0,
		Weight:        r.Weight,
		Enabled:       r.Enabled,
		Extra:         r.ExtraMap(),
		CreatedAt:     r.CreatedAt,
		UpdatedAt:     r.UpdatedAt,
	}
}

func (s *Server) handleListRelays(c *gin.Context) {
	var enabled *bool
	if raw := strings.TrimSpace(c.Query("enabled")); raw != "" {
		b, err := strconv.ParseBool(raw)
		if err != nil {
			writeErr(c, http.StatusBadRequest, "bad_request", "invalid enabled boolean")
			return
		}
		enabled = &b
	}
	rows, err := s.deps.ICE.List(c.Request.Context(), strings.TrimSpace(c.Query("kind")), strings.TrimSpace(c.Query("region")), enabled)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	out := make([]relayView, 0, len(rows))
	for _, r := range rows {
		out = append(out, toRelayView(r))
	}
	c.JSON(http.StatusOK, gin.H{"relays": out})
}

type createRelayRequest struct {
	Name       string               `json:"name" validate:"required,min=1,max=128"`
	Kind       string               `json:"kind" validate:"required,oneof=stun turn relay"`
	Endpoint   string               `json:"endpoint" validate:"required,min=1,max=255"`
	Region     string               `json:"region" validate:"max=64"`
	AuthConfig *ice.RelayAuthConfig `json:"authConfig"`
	Weight     *int                 `json:"weight"`
	Enabled    *bool                `json:"enabled"`
	Extra      map[string]any       `json:"extra"`
}

func (s *Server) handleCreateRelay(c *gin.Context) {
	p := mustPrincipal(c)
	var req createRelayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.validate.Struct(req); err != nil {
		writeErr(c, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	rec, err := s.deps.ICE.Create(c.Request.Context(), &p.UserID, ice.CreateInput{
		Name:       req.Name,
		Kind:       req.Kind,
		Endpoint:   req.Endpoint,
		Region:     req.Region,
		AuthConfig: req.AuthConfig,
		Weight:     req.Weight,
		Enabled:    req.Enabled,
		Extra:      req.Extra,
	})
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusCreated, toRelayView(rec))
}

type updateRelayRequest struct {
	Name       *string              `json:"name"`
	Kind       *string              `json:"kind"`
	Endpoint   *string              `json:"endpoint"`
	Region     *string              `json:"region"`
	AuthConfig *ice.RelayAuthConfig `json:"authConfig"`
	Weight     *int                 `json:"weight"`
	Enabled    *bool                `json:"enabled"`
	Extra      map[string]any       `json:"extra"`
}

func (s *Server) handleUpdateRelay(c *gin.Context) {
	p := mustPrincipal(c)
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	var req updateRelayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	rec, err := s.deps.ICE.Update(c.Request.Context(), p.UserID, id, ice.UpdateInput{
		Name:       req.Name,
		Kind:       req.Kind,
		Endpoint:   req.Endpoint,
		Region:     req.Region,
		AuthConfig: req.AuthConfig,
		Weight:     req.Weight,
		Enabled:    req.Enabled,
		Extra:      req.Extra,
	})
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, toRelayView(rec))
}

func (s *Server) handleDeleteRelay(c *gin.Context) {
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	if err := s.deps.ICE.Delete(c.Request.Context(), id); err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// -----------------------------------------------------------------------------
// 5. Connections (/v1/connections — Real Connection Audit)
// -----------------------------------------------------------------------------

func (s *Server) handleListConnections(c *gin.Context) {
	p := mustPrincipal(c)
	f := mesh.ConnectionFilter{
		Status:   strings.TrimSpace(c.Query("status")),
		PathKind: strings.TrimSpace(c.Query("path_kind")),
	}
	if raw := strings.TrimSpace(c.Query("node_id")); raw != "" {
		uid, err := uuid.Parse(raw)
		if err != nil {
			writeErr(c, http.StatusBadRequest, "bad_request", "invalid node_id uuid")
			return
		}
		f.NodeID = &uid
	}
	if raw := strings.TrimSpace(c.Query("from")); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeErr(c, http.StatusBadRequest, "bad_request", "invalid from RFC3339 timestamp")
			return
		}
		f.From = &t
	}
	if raw := strings.TrimSpace(c.Query("to")); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeErr(c, http.StatusBadRequest, "bad_request", "invalid to RFC3339 timestamp")
			return
		}
		f.To = &t
	}
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		f.Limit, _ = strconv.Atoi(raw)
	}
	if raw := strings.TrimSpace(c.Query("offset")); raw != "" {
		f.Offset, _ = strconv.Atoi(raw)
	}

	records, total, err := s.deps.Mesh.ListConnections(c.Request.Context(), p, f)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"connections": records,
		"total":       total,
	})
}

type reportConnectionRequest struct {
	ConnectionID  string     `json:"connectionId"`
	SrcNodeID     string     `json:"srcNodeId" validate:"required,uuid"`
	SrcOwnerID    string     `json:"srcOwnerId"`
	DstNodeID     string     `json:"dstNodeId" validate:"required,uuid"`
	DstOwnerID    string     `json:"dstOwnerId"`
	Capability    string     `json:"capability"`
	PathKind      string     `json:"pathKind" validate:"required,oneof=p2p turn relay"`
	RelayEndpoint string     `json:"relayEndpoint"`
	RTTMs         *int       `json:"rttMs"`
	Status        string     `json:"status" validate:"required,oneof=active closed rejected"`
	CloseReason   string     `json:"closeReason"`
	StartedAt     *time.Time `json:"startedAt"`
	EndedAt       *time.Time `json:"endedAt"`
}

func (s *Server) handleReportConnection(c *gin.Context) {
	p := mustPrincipal(c)
	var req reportConnectionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.validate.Struct(req); err != nil {
		writeErr(c, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	srcNodeID, _ := uuid.Parse(req.SrcNodeID)
	dstNodeID, _ := uuid.Parse(req.DstNodeID)
	srcOwnerID := p.UserID
	if req.SrcOwnerID != "" {
		if parsed, err := uuid.Parse(req.SrcOwnerID); err == nil {
			srcOwnerID = parsed
		}
	}
	dstOwnerID := p.UserID
	if req.DstOwnerID != "" {
		if parsed, err := uuid.Parse(req.DstOwnerID); err == nil {
			dstOwnerID = parsed
		}
	} else if dstNode, err := s.deps.Mesh.ResolveNode(c.Request.Context(), dstNodeID.String()); err == nil {
		dstOwnerID = dstNode.OwnerID
	}

	rec, err := s.deps.Mesh.RecordConnection(c.Request.Context(), mesh.ConnectionReportInput{
		ConnectionID:  req.ConnectionID,
		SrcNodeID:     srcNodeID,
		SrcOwnerID:    srcOwnerID,
		DstNodeID:     dstNodeID,
		DstOwnerID:    dstOwnerID,
		Capability:    req.Capability,
		PathKind:      req.PathKind,
		RelayEndpoint: req.RelayEndpoint,
		RTTMs:         req.RTTMs,
		Status:        req.Status,
		CloseReason:   req.CloseReason,
		StartedAt:     req.StartedAt,
		EndedAt:       req.EndedAt,
	})
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusCreated, rec)
}
