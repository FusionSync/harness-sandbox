package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/harness-sandbox/harness-sandbox/internal/control/instance"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

// -----------------------------------------------------------------------------
// 6. Instances & Fixed-Container Hosts
// -----------------------------------------------------------------------------

func (s *Server) handleListInstances(c *gin.Context) {
	p := mustPrincipal(c)
	f := instance.ListFilter{
		Phase:    strings.TrimSpace(c.Query("phase")),
		Provider: strings.TrimSpace(c.Query("provider")),
	}
	if raw := strings.TrimSpace(c.Query("owner_id")); raw != "" {
		uid, err := uuid.Parse(raw)
		if err != nil {
			writeErr(c, http.StatusBadRequest, "bad_request", "invalid owner_id uuid")
			return
		}
		f.OwnerID = &uid
	}
	views, err := s.deps.Instances.List(c.Request.Context(), p, f)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"instances": views})
}

type createInstanceRequest struct {
	OwnerID      string             `json:"ownerId"`
	NodeID       string             `json:"nodeId"`
	Provider     string             `json:"provider" validate:"omitempty,oneof=sandbox_slot k8s_container cloud_vm"`
	DesiredState string             `json:"desiredState" validate:"omitempty,oneof=running stopped"`
	Spec         store.InstanceSpec `json:"spec"`
	Extra        map[string]any     `json:"extra"`
	StartNow     bool               `json:"startNow"`
}

func (s *Server) handleCreateInstance(c *gin.Context) {
	p := mustPrincipal(c)
	var req createInstanceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.validate.Struct(req); err != nil {
		writeErr(c, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	in := instance.CreateInput{
		Provider:     req.Provider,
		DesiredState: req.DesiredState,
		Spec:         req.Spec,
		Extra:        req.Extra,
		StartNow:     req.StartNow,
	}
	if req.OwnerID != "" {
		uid, err := uuid.Parse(req.OwnerID)
		if err != nil {
			writeErr(c, http.StatusBadRequest, "bad_request", "invalid ownerId uuid")
			return
		}
		in.OwnerID = uid
	}
	if req.NodeID != "" {
		nid, err := uuid.Parse(req.NodeID)
		if err != nil {
			writeErr(c, http.StatusBadRequest, "bad_request", "invalid nodeId uuid")
			return
		}
		in.NodeID = &nid
	}
	view, err := s.deps.Instances.Create(c.Request.Context(), p, in)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusCreated, view)
}

func (s *Server) handleGetInstance(c *gin.Context) {
	p := mustPrincipal(c)
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	view, err := s.deps.Instances.Get(c.Request.Context(), p, id)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, view)
}

func (s *Server) handleDeleteInstance(c *gin.Context) {
	p := mustPrincipal(c)
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	if err := s.deps.Instances.Delete(c.Request.Context(), p, id); err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) handleStartInstance(c *gin.Context) {
	p := mustPrincipal(c)
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	view, err := s.deps.Instances.Start(c.Request.Context(), p, id)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, view)
}

func (s *Server) handleSuspendInstance(c *gin.Context) {
	p := mustPrincipal(c)
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	view, err := s.deps.Instances.Suspend(c.Request.Context(), p, id)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, view)
}

func (s *Server) handleStopInstance(c *gin.Context) {
	p := mustPrincipal(c)
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	view, err := s.deps.Instances.Stop(c.Request.Context(), p, id)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	c.JSON(http.StatusOK, view)
}

func (s *Server) handleInstanceProxy(c *gin.Context) {
	p := mustPrincipal(c)
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	subPath := c.Param("path")
	if subPath == "" {
		subPath = "/"
	}
	s.proxy.ServeProxy(c, p, id, subPath)
}

// Fixed-container host runtime endpoints (/v1/hosts)

func (s *Server) handleListHosts(c *gin.Context) {
	if s.deps.Hosts == nil {
		c.JSON(http.StatusOK, gin.H{"hosts": []instance.HostNode{}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"hosts": s.deps.Hosts.List()})
}

type registerHostRequest struct {
	HostID   string                `json:"hostId" validate:"required"`
	BaseURL  string                `json:"baseUrl" validate:"required"`
	Provider string                `json:"provider"`
	Capacity supervisorv1.Capacity `json:"capacity"`
}

func (s *Server) handleRegisterHost(c *gin.Context) {
	var req registerHostRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.validate.Struct(req); err != nil {
		writeErr(c, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	h := s.deps.Hosts.Register(req.HostID, req.BaseURL, req.Provider, req.Capacity)
	c.JSON(http.StatusOK, h)
}

type heartbeatHostRequest struct {
	HostID        string                `json:"hostId" validate:"required"`
	BaseURL       string                `json:"baseUrl"`
	Capacity      supervisorv1.Capacity `json:"capacity"`
	MemoryUsedMiB int64                 `json:"memoryUsedMib"`
	MemoryCapMiB  int64                 `json:"memoryCapMib"`
}

func (s *Server) handleHeartbeatHost(c *gin.Context) {
	var req heartbeatHostRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.validate.Struct(req); err != nil {
		writeErr(c, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	h := s.deps.Hosts.Heartbeat(req.HostID, req.BaseURL, req.Capacity, req.MemoryUsedMiB, req.MemoryCapMiB)
	c.JSON(http.StatusOK, h)
}
