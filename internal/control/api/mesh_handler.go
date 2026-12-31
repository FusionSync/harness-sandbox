package api

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/controlv1"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/meshv1"
)

func (s *HTTPServer) buildMeshMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle(meshv1.PathChallenge, s.withAuth(http.HandlerFunc(s.handleMeshChallenge)))
	mux.Handle(meshv1.PathRegister, s.withAuth(http.HandlerFunc(s.handleMeshRegister)))
	mux.Handle(meshv1.PathEndpoints, s.withAuth(http.HandlerFunc(s.handleMeshEndpoints)))
	mux.Handle(meshv1.PathReady, s.withAuth(http.HandlerFunc(s.handleMeshReady)))
	mux.Handle(meshv1.PathToken, s.withAuth(http.HandlerFunc(s.handleMeshToken)))
	mux.Handle(meshv1.PathICEServers, s.withAuth(http.HandlerFunc(s.handleMeshICEServers)))
	mux.Handle(meshv1.PathDevices, s.withAuth(http.HandlerFunc(s.handleMeshDevices)))
	mux.Handle(meshv1.PathSignal, s.withAuth(http.HandlerFunc(s.handleMeshSignal)))
	mux.Handle(meshv1.PathClose, s.withAuth(http.HandlerFunc(s.handleMeshClose)))
	mux.Handle(meshv1.PathAuditReport, s.withAuth(http.HandlerFunc(s.handleMeshAuditReport)))
	mux.Handle(meshv1.PathTerminalDetail, s.withAuth(http.HandlerFunc(s.handleTerminalDetail)))
	mux.Handle(meshv1.PathTerminalUpdate, s.withAuth(http.HandlerFunc(s.handleTerminalUpdate)))
	mux.Handle(meshv1.PathReportRegister, s.withAuth(http.HandlerFunc(s.handleReportRegister)))
	mux.Handle(meshv1.PathReportHeartbeat, s.withAuth(http.HandlerFunc(s.handleReportHeartbeat)))
	mux.Handle(meshv1.PathReportClose, s.withAuth(http.HandlerFunc(s.handleReportClose)))
	return mux
}

func (s *HTTPServer) handleMeshChallenge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	p, _ := auth.FromContext(r.Context())
	var req meshv1.ChallengeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	ch, err := s.deps.Mesh.Challenge(r.Context(), p, ids.NodeID(req.TerminalID))
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, meshv1.ChallengeResponse{
		Nonce:     base64.StdEncoding.EncodeToString(ch.Nonce),
		ExpiresAt: ch.ExpiresAt,
	})
}

func (s *HTTPServer) handleMeshRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	p, _ := auth.FromContext(r.Context())
	var req meshv1.RegisterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	pubKey, err := decodeFlexibleBytes(req.PublicKey)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid public_key encoding")
		return
	}
	nonce, err := decodeFlexibleBytes(req.Nonce)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid nonce encoding")
		return
	}
	sig, err := decodeFlexibleBytes(req.Signature)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid signature encoding")
		return
	}

	node, err := s.deps.Mesh.Register(r.Context(), p, mesh.RegisterInput{
		NodeID:       ids.NodeID(req.TerminalID),
		DeviceNetID:  ids.DeviceNetID(req.DeviceNetID),
		PublicKey:    pubKey,
		Nonce:        nonce,
		Signature:    sig,
		BootID:       ids.BootID(req.BootID),
		Kind:         mesh.Kind(req.Kind),
		DisplayName:  req.DisplayName,
		Hostname:     req.Hostname,
		Capabilities: req.Capabilities,
		Endpoints:    req.Endpoints,
	})
	if err != nil {
		mapDomainError(w, err)
		return
	}

	var cp meshv1.ControlPlane
	if s.deps.Hub != nil {
		wsURL, tok, exp, err := s.deps.Hub.IssueChannelToken(r.Context(), node.Key, time.Hour)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		cp = meshv1.ControlPlane{WebsocketURL: wsURL, Token: tok, ExpiresAt: exp}
	}

	iceServers, relayURLs, relayServices, cfgVer, err := s.buildICEAndRelays(r, node.Key.NodeID)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	if cfgVer < node.ConfigVersion {
		cfgVer = node.ConfigVersion
	}

	writeJSON(w, http.StatusOK, meshv1.RegisterResponse{
		ControlPlane:  cp,
		ICEServers:    iceServers,
		RelayURLs:     relayURLs,
		RelayServices: relayServices,
		ConfigVersion: cfgVer,
	})
}

func (s *HTTPServer) handleMeshEndpoints(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	p, _ := auth.FromContext(r.Context())
	var req meshv1.EndpointsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.deps.Mesh.UpdateEndpoints(r.Context(), p, ids.NodeID(req.TerminalID), ids.BootID(req.BootID), req.Endpoints); err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *HTTPServer) handleMeshReady(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	p, _ := auth.FromContext(r.Context())
	var req meshv1.ReadyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.deps.Mesh.Ready(r.Context(), p, ids.NodeID(req.TerminalID), ids.BootID(req.BootID)); err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *HTTPServer) handleMeshToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	p, _ := auth.FromContext(r.Context())
	var req struct {
		TerminalID string `json:"terminal_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	nodeID := ids.NodeID(req.TerminalID)
	if nodeID == "" {
		nodeID = ids.NodeID(p.Subject)
	}
	nodeKey := ids.NodeKey{Owner: p.Owner(), NodeID: nodeID}
	if s.deps.Hub == nil {
		writeError(w, http.StatusServiceUnavailable, "no_signal_hub", "signal hub not configured")
		return
	}
	wsURL, tok, exp, err := s.deps.Hub.IssueChannelToken(r.Context(), nodeKey, time.Hour)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, meshv1.TokenResponse{
		ControlPlane: meshv1.ControlPlane{
			WebsocketURL: wsURL,
			Token:        tok,
			ExpiresAt:    exp,
		},
	})
}

func (s *HTTPServer) handleMeshICEServers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	p, _ := auth.FromContext(r.Context())
	var req struct {
		TerminalID string `json:"terminal_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	nodeID := ids.NodeID(req.TerminalID)
	if nodeID == "" {
		nodeID = ids.NodeID(p.Subject)
	}
	iceServers, _, _, _, err := s.buildICEAndRelays(r, nodeID)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, meshv1.ICEServersResponse{ICEServers: iceServers})
}

func (s *HTTPServer) handleMeshDevices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	p, _ := auth.FromContext(r.Context())
	nodes, err := s.deps.Mesh.List(r.Context(), p, mesh.ListFilter{IncludeShared: true})
	if err != nil {
		mapDomainError(w, err)
		return
	}
	devices := make([]meshv1.Device, 0, len(nodes))
	for _, n := range nodes {
		devices = append(devices, toMeshDevice(n))
	}
	writeJSON(w, http.StatusOK, meshv1.DevicesResponse{Devices: devices})
}

func (s *HTTPServer) handleMeshSignal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	p, _ := auth.FromContext(r.Context())
	var req meshv1.SignalRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if req.ToTerminalID == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "to_terminal_id is required")
		return
	}

	res, err := s.deps.Signal.Send(r.Context(), p, signal.Envelope{
		From:         ids.NodeKey{Owner: p.Owner(), NodeID: ids.NodeID(req.FromTerminalID)},
		To:           ids.NodeKey{Owner: p.Owner(), NodeID: ids.NodeID(req.ToTerminalID)},
		TargetBootID: ids.BootID(req.ToBootID),
		Kind:         req.Kind,
		Payload:      req.Payload,
	})
	if err != nil {
		mapDomainError(w, err)
		return
	}

	if res.Waking {
		retryMs := res.RetryAfter.Milliseconds()
		if retryMs <= 0 {
			retryMs = 1500
		}
		writeJSON(w, http.StatusAccepted, meshv1.SignalResponse{
			OK:           true,
			Waking:       true,
			RetryAfterMs: retryMs,
		})
		return
	}
	writeJSON(w, http.StatusOK, meshv1.SignalResponse{OK: true})
}

func (s *HTTPServer) handleMeshClose(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	p, _ := auth.FromContext(r.Context())
	var req meshv1.CloseRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if req.PeerID != "" && s.deps.Signal != nil {
		payload, _ := json.Marshal(map[string]string{"reason": req.Reason})
		_, _ = s.deps.Signal.Send(r.Context(), p, signal.Envelope{
			From:    ids.NodeKey{Owner: p.Owner(), NodeID: ids.NodeID(req.TerminalID)},
			To:      ids.NodeKey{Owner: p.Owner(), NodeID: ids.NodeID(req.PeerID)},
			Kind:    "close",
			Payload: payload,
		})
	} else if req.TerminalID != "" {
		_ = s.deps.Mesh.Close(r.Context(), p, ids.NodeID(req.TerminalID), "")
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *HTTPServer) handleMeshAuditReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	var req meshv1.AuditReport
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *HTTPServer) handleTerminalDetail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	p, _ := auth.FromContext(r.Context())
	var req meshv1.TerminalDetailRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	node, err := s.deps.Mesh.Get(r.Context(), ids.NodeKey{Owner: p.Owner(), NodeID: ids.NodeID(req.TerminalID)})
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toMeshDevice(node))
}

func (s *HTTPServer) handleTerminalUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	p, _ := auth.FromContext(r.Context())
	var req meshv1.TerminalUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	node, err := s.deps.Mesh.Update(r.Context(), p, ids.NodeID(req.TerminalID), req.AllowRemoteAccess, req.DisplayName)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toMeshDevice(node))
}

func (s *HTTPServer) handleReportRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	p, _ := auth.FromContext(r.Context())
	var req meshv1.ReportRegisterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	rep, ok := s.deps.Mesh.(interface {
		ReportRegister(ctx interface{ Done() <-chan struct{} }, p auth.Principal, bootID ids.BootID, hostname string) (mesh.Node, time.Duration, error)
	})
	_ = rep
	_ = ok
	if dr, ok := s.deps.Mesh.(*mesh.DefaultRegistry); ok {
		node, interval, err := dr.ReportRegister(r.Context(), p, ids.BootID(req.BootID), req.Hostname)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, meshv1.ReportRegisterResponse{
			TerminalID:               string(node.Key.NodeID),
			HeartbeatIntervalSeconds: int(interval / time.Second),
		})
		return
	}
	writeError(w, http.StatusNotImplemented, "not_supported", "report register unsupported by registry implementation")
}

func (s *HTTPServer) handleReportHeartbeat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	p, _ := auth.FromContext(r.Context())
	var req meshv1.ReportHeartbeatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	interval, err := s.deps.Mesh.Heartbeat(r.Context(), p, ids.NodeID(req.TerminalID), ids.BootID(req.BootID))
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, meshv1.ReportHeartbeatResponse{
		HeartbeatIntervalSeconds: int(interval / time.Second),
	})
}

func (s *HTTPServer) handleReportClose(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	p, _ := auth.FromContext(r.Context())
	var req meshv1.ReportCloseRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if dr, ok := s.deps.Mesh.(*mesh.DefaultRegistry); ok {
		if err := dr.CloseByBoot(r.Context(), p, ids.BootID(req.BootID)); err != nil {
			mapDomainError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// Northbound /v1/nodes handlers (camelCase controlv1.NodeView).
func (s *HTTPServer) handleListNodes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
		return
	}
	p, _ := auth.FromContext(r.Context())
	nodes, err := s.deps.Mesh.List(r.Context(), p, mesh.ListFilter{IncludeShared: true})
	if err != nil {
		mapDomainError(w, err)
		return
	}
	out := make([]controlv1.NodeView, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, toNodeView(n))
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": out, "nextCursor": ""})
}

func (s *HTTPServer) handleGetNode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
		return
	}
	p, _ := auth.FromContext(r.Context())
	nodeID := strings.TrimPrefix(r.URL.Path, "/v1/nodes/")
	if nodeID == "" || strings.Contains(nodeID, "/") {
		writeError(w, http.StatusNotFound, "not_found", "invalid node id")
		return
	}
	node, err := s.deps.Mesh.Get(r.Context(), ids.NodeKey{Owner: p.Owner(), NodeID: ids.NodeID(nodeID)})
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toNodeView(node))
}

func (s *HTTPServer) buildICEAndRelays(r *http.Request, nodeID ids.NodeID) ([]meshv1.ICEServer, []string, []meshv1.RelayService, int64, error) {
	if s.deps.ICE == nil {
		return nil, nil, nil, 1, nil
	}
	servers, err := s.deps.ICE.ICEServers(r.Context(), nodeID, 0)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	relays, err := s.deps.ICE.Relays(r.Context(), nodeID)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	outICE := make([]meshv1.ICEServer, 0, len(servers))
	for _, sv := range servers {
		outICE = append(outICE, meshv1.ICEServer{
			URLs:       sv.URLs,
			Username:   sv.Username,
			Credential: sv.Credential,
		})
	}
	outRelays := make([]meshv1.RelayService, 0, len(relays))
	var relayURLs []string
	for _, rl := range relays {
		outRelays = append(outRelays, meshv1.RelayService{
			ID:         rl.ID,
			Multiaddrs: rl.Multiaddrs,
		})
		relayURLs = append(relayURLs, rl.Multiaddrs...)
	}
	return outICE, relayURLs, outRelays, s.deps.ICE.ConfigVersion(), nil
}

func toMeshDevice(n mesh.Node) meshv1.Device {
	return meshv1.Device{
		TerminalID:        string(n.Key.NodeID),
		DeviceNetID:       string(n.DeviceNetID),
		Kind:              string(n.Kind),
		DisplayName:       n.DisplayName,
		Hostname:          n.Hostname,
		Online:            n.Presence == mesh.PresenceOnline,
		Presence:          string(n.Presence),
		AllowRemoteAccess: n.AllowRemoteAccess,
		Endpoints:         n.Endpoints,
	}
}

func toNodeView(n mesh.Node) controlv1.NodeView {
	v := controlv1.NodeView{
		NodeID:            string(n.Key.NodeID),
		DeviceNetID:       string(n.DeviceNetID),
		PublicKey:         base64.StdEncoding.EncodeToString(n.PublicKey),
		Kind:              controlv1.NodeKind(n.Kind),
		Owner:             controlv1.Owner{TenantID: string(n.Key.Owner.TenantID), UserID: string(n.Key.Owner.UserID)},
		DisplayName:       n.DisplayName,
		Hostname:          n.Hostname,
		Capabilities:      n.Capabilities,
		Endpoints:         n.Endpoints,
		AllowRemoteAccess: n.AllowRemoteAccess,
		Presence:          controlv1.Presence(n.Presence),
		BootID:            string(n.BootID),
		ConfigVersion:     n.ConfigVersion,
		LastSeenAt:        n.LastSeenAt,
		LeaseExpiresAt:    n.LeaseExpiresAt,
	}
	if n.SandboxRef != nil {
		v.SandboxRef = &controlv1.SandboxRef{
			SandboxID: string(n.SandboxRef.SandboxID),
			Pool:      controlv1.Pool(n.SandboxRef.Pool),
			Intent:    controlv1.DesiredState(n.SandboxRef.Intent),
		}
	}
	return v
}

func decodeFlexibleBytes(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if strings.HasPrefix(raw, "-----BEGIN ") {
		return []byte(raw), nil
	}
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil {
		return b, nil
	}
	if b, err := base64.RawURLEncoding.DecodeString(raw); err == nil {
		return b, nil
	}
	if b, err := hex.DecodeString(raw); err == nil {
		return b, nil
	}
	return []byte(raw), nil
}
