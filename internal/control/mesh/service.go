package mesh

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/lease"
	"github.com/harness-sandbox/harness-sandbox/internal/control/policy"
	"github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/meshv1"
)

// Sentinel errors for Mesh / Node / Connection services.
var (
	ErrNodeNotFound = errors.New("mesh: node not found")
	ErrNodeArchived = errors.New("mesh: node is archived")
	ErrStaleBoot    = errors.New("mesh: stale boot_id")
	ErrForbidden    = errors.New("mesh: forbidden")
	ErrInvalidInput = errors.New("mesh: invalid input")
)

// ReadyEvent is emitted whenever a node completes /devicenet/ready.
type ReadyEvent struct {
	NodeID   uuid.UUID
	OwnerID  uuid.UUID
	BootID   string
	Terminal string
}

// WakeResult is returned by a WakeHook when intercepting a signal to an offline/suspended node.
type WakeResult struct {
	Handled    bool
	Waking     bool
	RetryAfter time.Duration
	Rejected   bool
	Reason     string
}

// WakeHook is installed by the instance subsystem so dialing an offline node linked via
// instances.node_id triggers sub-second Click-to-Wake without any DB FK.
type WakeHook func(ctx context.Context, target store.Node, env signal.Envelope) (WakeResult, error)

// NodeView combines persistent `nodes` columns with live Redis/memory presence metadata.
type NodeView struct {
	ID           uuid.UUID      `json:"id"`
	DeviceNetID  string         `json:"deviceNetId"`
	PublicKey    string         `json:"publicKey"`
	OwnerID      uuid.UUID      `json:"ownerId"`
	DisplayName  string         `json:"displayName"`
	Capabilities []string       `json:"capabilities"`
	Status       string         `json:"status"`
	Presence     string         `json:"presence"`
	BootID       string         `json:"bootId,omitempty"`
	Endpoints    []string       `json:"endpoints,omitempty"`
	LastSeenAt   *time.Time     `json:"lastSeenAt,omitempty"`
	Extra        map[string]any `json:"extra,omitempty"`
	CreatedAt    time.Time      `json:"createdAt"`
	UpdatedAt    time.Time      `json:"updatedAt"`
}

// RegisterInput is the decoded input for POST /v1/mesh/devicenet/register.
type RegisterInput struct {
	TerminalID   string
	InstanceID   string // optional: auto-backfills instances.node_id = node.id (zero DB FK)
	DeviceNetID  string
	PublicKey    []byte
	Nonce        []byte
	Signature    []byte
	BootID       string
	Kind         string
	DisplayName  string
	Hostname     string
	Capabilities []string
	Endpoints    []string
}

// ListNodesFilter filters GET /v1/nodes.
type ListNodesFilter struct {
	Status  string // "active" | "archived" | "" (all)
	IDs     []uuid.UUID
	OwnerID *uuid.UUID
}

// ConnectionFilter filters GET /v1/connections.
type ConnectionFilter struct {
	Status   string
	NodeID   *uuid.UUID
	PathKind string
	From     *time.Time
	To       *time.Time
	Limit    int
	Offset   int
}

// ConnectionReportInput inserts or updates a connection_records fact row.
type ConnectionReportInput struct {
	ConnectionID  string
	SrcNodeID     uuid.UUID
	SrcOwnerID    uuid.UUID
	DstNodeID     uuid.UUID
	DstOwnerID    uuid.UUID
	Capability    string
	PathKind      string
	RelayEndpoint string
	RTTMs         *int
	Status        string
	CloseReason   string
	StartedAt     *time.Time
	EndedAt       *time.Time
}

type challengeEntry struct {
	nonce     []byte
	ownerID   uuid.UUID
	expiresAt time.Time
}

// Service manages `nodes` (never hard-deleted), DeviceNet wire protocol,
// live presence (Redis/memory), signal routing + WakeHook, and `connection_records` audit.
type Service struct {
	db       *gorm.DB
	presence lease.PresenceStore
	policy   *policy.Engine
	hub      *signal.Hub
	clk      clock.Clock

	mu           sync.Mutex
	challenges   map[string]challengeEntry // base64(nonce) -> entry
	wakeHook     WakeHook
	onArchive    func(ctx context.Context, node store.Node)
	onReadyHooks []func(ctx context.Context, ev ReadyEvent)
}

// NewService constructs a mesh.Service.
func NewService(db *gorm.DB, presence lease.PresenceStore, pol *policy.Engine, hub *signal.Hub, clk clock.Clock) *Service {
	if clk == nil {
		clk = clock.Real()
	}
	if presence == nil {
		presence = lease.NewMemoryPresence(clk)
	}
	return &Service{
		db:         db,
		presence:   presence,
		policy:     pol,
		hub:        hub,
		clk:        clk,
		challenges: make(map[string]challengeEntry),
	}
}

// SetWakeHook installs the optional Click-to-Wake hook for offline nodes linked to instances.
func (s *Service) SetWakeHook(fn WakeHook) {
	s.mu.Lock()
	s.wakeHook = fn
	s.mu.Unlock()
}

// SetOnArchive installs a callback invoked when a node is archived.
func (s *Service) SetOnArchive(fn func(ctx context.Context, node store.Node)) {
	s.mu.Lock()
	s.onArchive = fn
	s.mu.Unlock()
}

// OnReady registers a callback invoked whenever a node completes /devicenet/ready.
func (s *Service) OnReady(fn func(ctx context.Context, ev ReadyEvent)) {
	s.mu.Lock()
	s.onReadyHooks = append(s.onReadyHooks, fn)
	s.mu.Unlock()
}

// Challenge issues a single-use 32-byte random nonce (valid 2 minutes).
func (s *Service) Challenge(_ context.Context, p auth.Principal) (nonce []byte, expiresAt time.Time, err error) {
	nonce = make([]byte, 32)
	if _, err = rand.Read(nonce); err != nil {
		return nil, time.Time{}, err
	}
	now := s.clk.Now().UTC()
	expiresAt = now.Add(2 * time.Minute)
	key := base64.StdEncoding.EncodeToString(nonce)

	s.mu.Lock()
	for k, v := range s.challenges {
		if !now.Before(v.expiresAt) {
			delete(s.challenges, k)
		}
	}
	s.challenges[key] = challengeEntry{
		nonce:     nonce,
		ownerID:   p.UserID,
		expiresAt: expiresAt,
	}
	s.mu.Unlock()
	return nonce, expiresAt, nil
}

func (s *Service) consumeChallenge(ownerID uuid.UUID, nonce []byte) error {
	key := base64.StdEncoding.EncodeToString(nonce)
	now := s.clk.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.challenges[key]
	if !ok {
		return ErrBadProof
	}
	delete(s.challenges, key)
	if !now.Before(entry.expiresAt) || entry.ownerID != ownerID {
		return ErrBadProof
	}
	return nil
}

// Register verifies the Ed25519 signature over a fresh challenge nonce, enforces
// device_net_id == derive(public_key), creates or updates the active `nodes` record,
// caches boot_id/endpoints in PresenceStore, and auto-backfills `instances.node_id`
// when registering with an instance_id (zero DB FK!).
func (s *Service) Register(ctx context.Context, p auth.Principal, in RegisterInput) (store.Node, error) {
	derivedID, rawPub, err := VerifyDeviceNetID(in.PublicKey, in.DeviceNetID)
	if err != nil {
		return store.Node{}, err
	}
	if err := s.consumeChallenge(p.UserID, in.Nonce); err != nil {
		return store.Node{}, err
	}
	if err := VerifyEd25519Proof(rawPub, in.Nonce, in.Signature); err != nil {
		return store.Node{}, err
	}

	caps := in.Capabilities
	if caps == nil {
		caps = []string{}
	}
	capsJSON, _ := json.Marshal(caps)

	extraMap := map[string]any{}
	if in.TerminalID != "" {
		extraMap["terminal_id"] = in.TerminalID
	}
	if in.Kind != "" {
		extraMap["kind"] = in.Kind
	}
	if in.Hostname != "" {
		extraMap["hostname"] = in.Hostname
	}
	if in.InstanceID != "" {
		extraMap["instance_id"] = in.InstanceID
	}

	var node store.Node
	err = s.db.WithContext(ctx).Where("device_net_id = ?", derivedID).First(&node).Error
	if err == nil {
		if node.Status == store.NodeStatusArchived {
			return store.Node{}, ErrNodeArchived
		}
		if node.OwnerID != p.UserID && !p.IsAdmin() {
			return store.Node{}, ErrForbidden
		}
		mergedExtra := node.ExtraMap()
		for k, v := range extraMap {
			mergedExtra[k] = v
		}
		extraBytes, _ := json.Marshal(mergedExtra)
		disp := node.DisplayName
		if strings.TrimSpace(in.DisplayName) != "" {
			disp = strings.TrimSpace(in.DisplayName)
		}
		updates := map[string]any{
			"public_key":   rawPub,
			"display_name": disp,
			"capabilities": datatypes.JSON(capsJSON),
			"extra":        datatypes.JSON(extraBytes),
			"updated_by":   p.UserID,
			"updated_at":   s.clk.Now().UTC(),
		}
		if uerr := s.db.WithContext(ctx).Model(&node).Updates(updates).Error; uerr != nil {
			return store.Node{}, uerr
		}
		if ferr := s.db.WithContext(ctx).First(&node, "id = ?", node.ID).Error; ferr != nil {
			return store.Node{}, ferr
		}
	} else if errors.Is(err, gorm.ErrRecordNotFound) {
		extraBytes, _ := json.Marshal(extraMap)
		disp := strings.TrimSpace(in.DisplayName)
		if disp == "" {
			disp = strings.TrimSpace(in.Hostname)
		}
		if disp == "" {
			disp = derivedID
		}
		node = store.Node{
			BaseModel: store.BaseModel{
				CreatedBy: &p.UserID,
				UpdatedBy: &p.UserID,
				Extra:     datatypes.JSON(extraBytes),
			},
			DeviceNetID:  derivedID,
			PublicKey:    rawPub,
			OwnerID:      p.UserID,
			DisplayName:  disp,
			Capabilities: datatypes.JSON(capsJSON),
			Status:       store.NodeStatusActive,
		}
		if cerr := s.db.WithContext(ctx).Create(&node).Error; cerr != nil {
			return store.Node{}, cerr
		}
	} else {
		return store.Node{}, err
	}

	// Update live presence cache with fresh boot_id and endpoints.
	bootID := strings.TrimSpace(in.BootID)
	if bootID == "" {
		bootID = store.NewUUIDv7().String()
	}
	_ = s.presence.SetPresence(ctx, node.ID.String(), lease.PresenceState{
		Presence:   "online",
		BootID:     bootID,
		Endpoints:  append([]string(nil), in.Endpoints...),
		LastSeenAt: s.clk.Now().UTC(),
	}, 5*time.Minute)

	// Auto-backfill instances.node_id when instance_id (or terminal_id == instance UUID) is supplied.
	instCandidate := strings.TrimSpace(in.InstanceID)
	if instCandidate == "" {
		instCandidate = strings.TrimSpace(in.TerminalID)
	}
	if instUUID, perr := uuid.Parse(instCandidate); perr == nil {
		s.backfillInstanceNodeID(ctx, p, instUUID, node.ID)
	}

	return node, nil
}

func (s *Service) backfillInstanceNodeID(ctx context.Context, p auth.Principal, instanceID, nodeID uuid.UUID) {
	var inst store.Instance
	if err := s.db.WithContext(ctx).First(&inst, "id = ?", instanceID).Error; err != nil {
		return
	}
	if inst.OwnerID != p.UserID && !p.IsAdmin() {
		return
	}
	if inst.NodeID != nil && *inst.NodeID == nodeID {
		return
	}
	// Clear any previous instance pointing to this node_id (partial unique safety), then set.
	_ = s.db.WithContext(ctx).Model(&store.Instance{}).
		Where("node_id = ? AND id <> ?", nodeID, instanceID).
		Update("node_id", nil).Error
	_ = s.db.WithContext(ctx).Model(&inst).Updates(map[string]any{
		"node_id":    nodeID,
		"updated_by": p.UserID,
		"updated_at": s.clk.Now().UTC(),
	}).Error
}

// ResolveNode locates an active node by UUID, device_net_id, extra.terminal_id, or linked instance UUID.
func (s *Service) ResolveNode(ctx context.Context, identifier string) (store.Node, error) {
	idStr := strings.TrimSpace(identifier)
	if idStr == "" {
		return store.Node{}, ErrNodeNotFound
	}
	var node store.Node
	if uid, err := uuid.Parse(idStr); err == nil {
		if err := s.db.WithContext(ctx).First(&node, "id = ?", uid).Error; err == nil {
			return node, nil
		}
		// Fallback: check if identifier is an instance UUID linked to a node_id.
		var inst store.Instance
		if err := s.db.WithContext(ctx).First(&inst, "id = ?", uid).Error; err == nil && inst.NodeID != nil {
			if err := s.db.WithContext(ctx).First(&node, "id = ?", *inst.NodeID).Error; err == nil {
				return node, nil
			}
		}
	}
	if err := s.db.WithContext(ctx).Where("device_net_id = ?", idStr).First(&node).Error; err == nil {
		return node, nil
	}
	// Fallback: match extra.terminal_id across active nodes (for DeviceNet wire compat).
	var candidates []store.Node
	if err := s.db.WithContext(ctx).Where("status = ?", store.NodeStatusActive).Find(&candidates).Error; err == nil {
		for _, c := range candidates {
			em := c.ExtraMap()
			if tid, _ := em["terminal_id"].(string); tid == idStr {
				return c, nil
			}
			if iid, _ := em["instance_id"].(string); iid == idStr {
				return c, nil
			}
		}
	}
	return store.Node{}, ErrNodeNotFound
}

// UpdateEndpoints updates cached multiaddr endpoints if boot_id matches.
func (s *Service) UpdateEndpoints(ctx context.Context, p auth.Principal, identifier, bootID string, endpoints []string) error {
	node, err := s.ResolveNode(ctx, identifier)
	if err != nil {
		return err
	}
	if node.Status == store.NodeStatusArchived {
		return ErrNodeArchived
	}
	if node.OwnerID != p.UserID && !p.IsAdmin() {
		return ErrForbidden
	}
	st, ok, _ := s.presence.GetPresence(ctx, node.ID.String())
	if ok && st.BootID != "" && bootID != "" && st.BootID != bootID {
		return ErrStaleBoot
	}
	st.Endpoints = append([]string(nil), endpoints...)
	if bootID != "" {
		st.BootID = bootID
	}
	st.LastSeenAt = s.clk.Now().UTC()
	return s.presence.SetPresence(ctx, node.ID.String(), st, 5*time.Minute)
}

// Ready marks a node online if boot_id matches current boot generation, refreshes presence TTL,
// and notifies Ready hooks (flushing held Click-to-Wake signals).
func (s *Service) Ready(ctx context.Context, p auth.Principal, identifier, bootID string) (store.Node, error) {
	node, err := s.ResolveNode(ctx, identifier)
	if err != nil {
		return store.Node{}, err
	}
	if node.Status == store.NodeStatusArchived {
		return store.Node{}, ErrNodeArchived
	}
	if node.OwnerID != p.UserID && !p.IsAdmin() {
		return store.Node{}, ErrForbidden
	}
	st, ok, _ := s.presence.GetPresence(ctx, node.ID.String())
	if ok && st.BootID != "" && bootID != "" && st.BootID != bootID {
		return store.Node{}, ErrStaleBoot
	}
	if bootID != "" {
		st.BootID = bootID
	}
	st.Presence = "online"
	st.LastSeenAt = s.clk.Now().UTC()
	if err := s.presence.SetPresence(ctx, node.ID.String(), st, 5*time.Minute); err != nil {
		return store.Node{}, err
	}

	ev := ReadyEvent{
		NodeID:   node.ID,
		OwnerID:  node.OwnerID,
		BootID:   st.BootID,
		Terminal: terminalAlias(node),
	}
	s.mu.Lock()
	hooks := append([]func(context.Context, ReadyEvent){}, s.onReadyHooks...)
	s.mu.Unlock()
	for _, fn := range hooks {
		fn(ctx, ev)
	}
	return node, nil
}

// MarkOffline marks a node offline in the live presence store.
func (s *Service) MarkOffline(ctx context.Context, p auth.Principal, identifier string) error {
	node, err := s.ResolveNode(ctx, identifier)
	if err != nil {
		return err
	}
	if node.OwnerID != p.UserID && !p.IsAdmin() {
		return ErrForbidden
	}
	return s.SetPresence(ctx, node.ID, "offline", "")
}

// SetPresence updates a node's live presence state (used by instance suspend/wake/stop).
func (s *Service) SetPresence(ctx context.Context, nodeID uuid.UUID, presence, bootID string) error {
	st, _, _ := s.presence.GetPresence(ctx, nodeID.String())
	st.Presence = presence
	if bootID != "" {
		st.BootID = bootID
	}
	st.LastSeenAt = s.clk.Now().UTC()
	ttl := 24 * time.Hour
	if presence == "online" {
		ttl = 5 * time.Minute
	}
	return s.presence.SetPresence(ctx, nodeID.String(), st, ttl)
}

// GetPresence retrieves a node's live presence state.
func (s *Service) GetPresence(ctx context.Context, nodeID uuid.UUID) lease.PresenceState {
	st, ok, _ := s.presence.GetPresence(ctx, nodeID.String())
	if !ok {
		return lease.PresenceState{Presence: "offline"}
	}
	return st
}

// GetNode fetches a node by UUID with authorization check.
func (s *Service) GetNode(ctx context.Context, p auth.Principal, id uuid.UUID) (NodeView, error) {
	var n store.Node
	if err := s.db.WithContext(ctx).First(&n, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return NodeView{}, ErrNodeNotFound
		}
		return NodeView{}, err
	}
	if !p.IsAdmin() && n.OwnerID != p.UserID {
		dec, err := s.policy.Evaluate(ctx, policy.EvalRequest{
			SubjectID:    p.UserID,
			Domain:       "mesh",
			ResourceType: store.PolicyResourceNode,
			ResourceID:   n.ID.String(),
			OwnerID:      n.OwnerID,
			Action:       "connect",
		})
		if err != nil || !dec.Allowed {
			return NodeView{}, ErrForbidden
		}
	}
	return s.ToNodeView(ctx, n), nil
}

// ListNodes returns nodes matching filter scoped to caller's visibility (own + policy-allowed, or all for admin).
func (s *Service) ListNodes(ctx context.Context, p auth.Principal, f ListNodesFilter) ([]NodeView, error) {
	tx := s.db.WithContext(ctx).Model(&store.Node{})
	if f.Status != "" {
		tx = tx.Where("status = ?", f.Status)
	}
	if len(f.IDs) > 0 {
		tx = tx.Where("id IN ?", f.IDs)
	}
	if f.OwnerID != nil {
		tx = tx.Where("owner_id = ?", *f.OwnerID)
	}
	var rows []store.Node
	if err := tx.Order("created_at DESC").Find(&rows).Error; err != nil {
		return nil, err
	}

	var out []NodeView
	for _, n := range rows {
		if !p.IsAdmin() && n.OwnerID != p.UserID {
			if n.Status != store.NodeStatusActive {
				continue
			}
			dec, err := s.policy.Evaluate(ctx, policy.EvalRequest{
				SubjectID:    p.UserID,
				Domain:       "mesh",
				ResourceType: store.PolicyResourceNode,
				ResourceID:   n.ID.String(),
				OwnerID:      n.OwnerID,
				Action:       "connect",
			})
			if err != nil || !dec.Allowed {
				continue
			}
		}
		out = append(out, s.ToNodeView(ctx, n))
	}
	if out == nil {
		out = []NodeView{}
	}
	return out, nil
}

// UpdateNode patches display_name, capabilities, and/or extra on an active node.
func (s *Service) UpdateNode(ctx context.Context, p auth.Principal, id uuid.UUID, displayName *string, capabilities []string, extra map[string]any) (NodeView, error) {
	var n store.Node
	if err := s.db.WithContext(ctx).First(&n, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return NodeView{}, ErrNodeNotFound
		}
		return NodeView{}, err
	}
	if n.OwnerID != p.UserID && !p.IsAdmin() {
		return NodeView{}, ErrForbidden
	}
	updates := map[string]any{
		"updated_by": p.UserID,
		"updated_at": s.clk.Now().UTC(),
	}
	if displayName != nil {
		updates["display_name"] = strings.TrimSpace(*displayName)
	}
	if capabilities != nil {
		raw, _ := json.Marshal(capabilities)
		updates["capabilities"] = datatypes.JSON(raw)
	}
	if extra != nil {
		merged := n.ExtraMap()
		for k, v := range extra {
			merged[k] = v
		}
		raw, _ := json.Marshal(merged)
		updates["extra"] = datatypes.JSON(raw)
	}
	if err := s.db.WithContext(ctx).Model(&n).Updates(updates).Error; err != nil {
		return NodeView{}, err
	}
	if err := s.db.WithContext(ctx).First(&n, "id = ?", id).Error; err != nil {
		return NodeView{}, err
	}
	return s.ToNodeView(ctx, n), nil
}

// ArchiveNode marks a node status='archived' — NEVER hard-deleting the row!
// Immediately severs active signaling WebSocket connections (1008) and invokes onArchive hook.
func (s *Service) ArchiveNode(ctx context.Context, actorID uuid.UUID, isAdmin bool, id uuid.UUID) (NodeView, error) {
	var n store.Node
	if err := s.db.WithContext(ctx).First(&n, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return NodeView{}, ErrNodeNotFound
		}
		return NodeView{}, err
	}
	if n.OwnerID != actorID && !isAdmin {
		return NodeView{}, ErrForbidden
	}
	if err := s.db.WithContext(ctx).Model(&n).Updates(map[string]any{
		"status":     store.NodeStatusArchived,
		"updated_by": actorID,
		"updated_at": s.clk.Now().UTC(),
	}).Error; err != nil {
		return NodeView{}, err
	}
	n.Status = store.NodeStatusArchived
	_ = s.SetPresence(ctx, n.ID, "offline", "")
	if s.hub != nil {
		s.hub.Disconnect(n.ID, websocket.ClosePolicyViolation)
	}
	s.mu.Lock()
	cb := s.onArchive
	s.mu.Unlock()
	if cb != nil {
		cb(ctx, n)
	}
	return s.ToNodeView(ctx, n), nil
}

// SendSignal evaluates policy_rules (domain='mesh', action='connect'), checks WakeHook
// for offline/suspended nodes linked via instances.node_id, and delivers over WebSocket Hub.
func (s *Service) SendSignal(ctx context.Context, p auth.Principal, fromIdent, toIdent, toBootID, kind string, payload json.RawMessage) (WakeResult, error) {
	target, err := s.ResolveNode(ctx, toIdent)
	if err != nil {
		return WakeResult{}, ErrNodeNotFound
	}
	if target.Status == store.NodeStatusArchived {
		return WakeResult{}, ErrNodeArchived
	}

	// Enforce 4 Policy Iron Laws (Deny overrides even for owner; non-owner requires Allow).
	dec, err := s.policy.Evaluate(ctx, policy.EvalRequest{
		SubjectID:    p.UserID,
		Domain:       "mesh",
		ResourceType: store.PolicyResourceNode,
		ResourceID:   target.ID.String(),
		OwnerID:      target.OwnerID,
		Action:       "connect",
	})
	if err != nil {
		return WakeResult{}, err
	}
	if !dec.Allowed {
		return WakeResult{Rejected: true, Reason: dec.Reason}, fmt.Errorf("%w: %s", ErrForbidden, dec.Reason)
	}

	env := signal.Envelope{
		From:         fromIdent,
		To:           toIdent,
		TargetBootID: toBootID,
		Kind:         kind,
		Payload:      payload,
		CreatedAt:    s.clk.Now().UTC(),
	}

	st := s.GetPresence(ctx, target.ID)
	if st.Presence != "online" {
		s.mu.Lock()
		hook := s.wakeHook
		s.mu.Unlock()
		if hook != nil {
			wr, werr := hook(ctx, target, env)
			if werr != nil {
				return wr, werr
			}
			if wr.Handled {
				return wr, nil
			}
		}
	}

	if s.hub != nil {
		if err := s.hub.Publish(ctx, target.ID, env); err != nil {
			return WakeResult{}, err
		}
	}
	return WakeResult{}, nil
}

// ListMeshDevices returns active nodes visible to caller in DeviceNet wire format (`meshv1.Device`).
func (s *Service) ListMeshDevices(ctx context.Context, p auth.Principal) ([]meshv1.Device, error) {
	views, err := s.ListNodes(ctx, p, ListNodesFilter{Status: store.NodeStatusActive})
	if err != nil {
		return nil, err
	}
	out := make([]meshv1.Device, 0, len(views))
	for _, v := range views {
		termID := v.ID.String()
		kind := "desktop"
		hostname := v.DisplayName
		if v.Extra != nil {
			if t, ok := v.Extra["terminal_id"].(string); ok && t != "" {
				termID = t
			}
			if k, ok := v.Extra["kind"].(string); ok && k != "" {
				kind = k
			}
			if h, ok := v.Extra["hostname"].(string); ok && h != "" {
				hostname = h
			}
		}
		out = append(out, meshv1.Device{
			NodeID:            v.ID.String(),
			TerminalID:        termID,
			DeviceNetID:       v.DeviceNetID,
			Kind:              kind,
			DisplayName:       v.DisplayName,
			Hostname:          hostname,
			Capabilities:      v.Capabilities,
			Online:            v.Presence == "online",
			Presence:          v.Presence,
			AllowRemoteAccess: true,
			Endpoints:         v.Endpoints,
		})
	}
	return out, nil
}

// ToNodeView enriches a persistent store.Node with live presence metadata.
func (s *Service) ToNodeView(ctx context.Context, n store.Node) NodeView {
	st := s.GetPresence(ctx, n.ID)
	var lastSeen *time.Time
	if !st.LastSeenAt.IsZero() {
		t := st.LastSeenAt
		lastSeen = &t
	}
	caps := n.CapabilityList()
	if caps == nil {
		caps = []string{}
	}
	return NodeView{
		ID:           n.ID,
		DeviceNetID:  n.DeviceNetID,
		PublicKey:    base64.StdEncoding.EncodeToString(n.PublicKey),
		OwnerID:      n.OwnerID,
		DisplayName:  n.DisplayName,
		Capabilities: caps,
		Status:       n.Status,
		Presence:     st.Presence,
		BootID:       st.BootID,
		Endpoints:    st.Endpoints,
		LastSeenAt:   lastSeen,
		Extra:        n.ExtraMap(),
		CreatedAt:    n.CreatedAt,
		UpdatedAt:    n.UpdatedAt,
	}
}

// -----------------------------------------------------------------------------
// Real Connection Audit (`connection_records` partitioned fact table)
// -----------------------------------------------------------------------------

// RecordConnection inserts a new connection_records row or updates an existing active
// connection_id when closing it.
func (s *Service) RecordConnection(ctx context.Context, in ConnectionReportInput) (store.ConnectionRecord, error) {
	in.ConnectionID = strings.TrimSpace(in.ConnectionID)
	if in.ConnectionID == "" {
		in.ConnectionID = "conn_" + store.NewUUIDv7().String()
	}
	if in.PathKind == "" {
		in.PathKind = store.PathKindP2P
	}
	if in.PathKind != store.PathKindP2P && in.PathKind != store.PathKindTURN && in.PathKind != store.PathKindRelay {
		return store.ConnectionRecord{}, fmt.Errorf("%w: invalid path_kind %q", ErrInvalidInput, in.PathKind)
	}
	if in.Status == "" {
		in.Status = store.ConnStatusActive
	}
	if in.Status != store.ConnStatusActive && in.Status != store.ConnStatusClosed && in.Status != store.ConnStatusRejected {
		return store.ConnectionRecord{}, fmt.Errorf("%w: invalid status %q", ErrInvalidInput, in.Status)
	}

	now := s.clk.Now().UTC()

	// If closing an existing active connection_id, update that row in place (preserving started_at partition key).
	if in.Status == store.ConnStatusClosed {
		var existing store.ConnectionRecord
		err := s.db.WithContext(ctx).
			Where("connection_id = ?", in.ConnectionID).
			Order("started_at DESC").
			First(&existing).Error
		if err == nil {
			ended := now
			if in.EndedAt != nil {
				ended = in.EndedAt.UTC()
			}
			updates := map[string]any{
				"status":       store.ConnStatusClosed,
				"close_reason": in.CloseReason,
				"ended_at":     &ended,
			}
			if in.RTTMs != nil {
				updates["rtt_ms"] = in.RTTMs
			}
			if in.RelayEndpoint != "" {
				updates["relay_endpoint"] = in.RelayEndpoint
			}
			if uerr := s.db.WithContext(ctx).Model(&store.ConnectionRecord{}).
				Where("id = ? AND started_at = ?", existing.ID, existing.StartedAt).
				Updates(updates).Error; uerr != nil {
				return store.ConnectionRecord{}, uerr
			}
			existing.Status = store.ConnStatusClosed
			existing.CloseReason = in.CloseReason
			existing.EndedAt = &ended
			if in.RTTMs != nil {
				existing.RTTMs = in.RTTMs
			}
			return existing, nil
		}
	}

	startedAt := now
	if in.StartedAt != nil && !in.StartedAt.IsZero() {
		startedAt = in.StartedAt.UTC()
	}
	endedAt := in.EndedAt
	if in.Status == store.ConnStatusClosed && endedAt == nil {
		t := now
		endedAt = &t
	}
	rec := store.ConnectionRecord{
		ID:            store.NewUUIDv7(),
		StartedAt:     startedAt,
		ConnectionID:  in.ConnectionID,
		SrcNodeID:     in.SrcNodeID,
		SrcOwnerID:    in.SrcOwnerID,
		DstNodeID:     in.DstNodeID,
		DstOwnerID:    in.DstOwnerID,
		Capability:    in.Capability,
		PathKind:      in.PathKind,
		RelayEndpoint: in.RelayEndpoint,
		RTTMs:         in.RTTMs,
		Status:        in.Status,
		CloseReason:   in.CloseReason,
		EndedAt:       endedAt,
	}
	if err := s.db.WithContext(ctx).Create(&rec).Error; err != nil {
		return store.ConnectionRecord{}, err
	}
	return rec, nil
}

// ReportMeshAudit translates DeviceNet wire `meshv1.AuditReport` into a genuine `connection_records` write.
func (s *Service) ReportMeshAudit(ctx context.Context, p auth.Principal, rep meshv1.AuditReport) (store.ConnectionRecord, error) {
	var detail struct {
		ConnectionID  string `json:"connection_id"`
		PeerID        string `json:"peer_id"`
		DstNodeID     string `json:"dst_node_id"`
		Capability    string `json:"capability"`
		PathKind      string `json:"path_kind"`
		RelayEndpoint string `json:"relay_endpoint"`
		RTTMs         *int   `json:"rtt_ms"`
		CloseReason   string `json:"close_reason"`
		Reason        string `json:"reason"`
	}
	if len(rep.Detail) > 0 {
		_ = json.Unmarshal(rep.Detail, &detail)
	}

	srcNode, err := s.ResolveNode(ctx, rep.TerminalID)
	srcID, srcOwner := uuid.Nil, p.UserID
	if err == nil {
		srcID = srcNode.ID
		srcOwner = srcNode.OwnerID
	}

	dstIdent := detail.DstNodeID
	if dstIdent == "" {
		dstIdent = detail.PeerID
	}
	dstID, dstOwner := srcID, srcOwner
	if dstIdent != "" {
		if dstNode, derr := s.ResolveNode(ctx, dstIdent); derr == nil {
			dstID = dstNode.ID
			dstOwner = dstNode.OwnerID
		} else if parsed, perr := uuid.Parse(dstIdent); perr == nil {
			dstID = parsed
		}
	}

	status := store.ConnStatusActive
	evLower := strings.ToLower(strings.TrimSpace(rep.Event))
	switch {
	case strings.Contains(evLower, "close") || strings.Contains(evLower, "disconnect") || strings.Contains(evLower, "end"):
		status = store.ConnStatusClosed
	case strings.Contains(evLower, "reject") || strings.Contains(evLower, "deny") || strings.Contains(evLower, "fail"):
		status = store.ConnStatusRejected
	}

	reason := detail.CloseReason
	if reason == "" {
		reason = detail.Reason
	}
	var startedAt *time.Time
	if !rep.At.IsZero() {
		t := rep.At.UTC()
		startedAt = &t
	}
	return s.RecordConnection(ctx, ConnectionReportInput{
		ConnectionID:  detail.ConnectionID,
		SrcNodeID:     srcID,
		SrcOwnerID:    srcOwner,
		DstNodeID:     dstID,
		DstOwnerID:    dstOwner,
		Capability:    detail.Capability,
		PathKind:      detail.PathKind,
		RelayEndpoint: detail.RelayEndpoint,
		RTTMs:         detail.RTTMs,
		Status:        status,
		CloseReason:   reason,
		StartedAt:     startedAt,
	})
}

// ListConnections queries real `connection_records` with pagination and filters.
func (s *Service) ListConnections(ctx context.Context, p auth.Principal, f ConnectionFilter) ([]store.ConnectionRecord, int64, error) {
	tx := s.db.WithContext(ctx).Model(&store.ConnectionRecord{})
	if !p.IsAdmin() {
		tx = tx.Where("src_owner_id = ? OR dst_owner_id = ?", p.UserID, p.UserID)
	}
	if f.Status != "" {
		tx = tx.Where("status = ?", f.Status)
	}
	if f.NodeID != nil && *f.NodeID != uuid.Nil {
		tx = tx.Where("src_node_id = ? OR dst_node_id = ?", *f.NodeID, *f.NodeID)
	}
	if f.PathKind != "" {
		tx = tx.Where("path_kind = ?", f.PathKind)
	}
	if f.From != nil {
		tx = tx.Where("started_at >= ?", f.From.UTC())
	}
	if f.To != nil {
		tx = tx.Where("started_at <= ?", f.To.UTC())
	}

	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	var rows []store.ConnectionRecord
	if err := tx.Order("started_at DESC").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	if rows == nil {
		rows = []store.ConnectionRecord{}
	}
	return rows, total, nil
}

func terminalAlias(n store.Node) string {
	if t, ok := n.ExtraMap()["terminal_id"].(string); ok && t != "" {
		return t
	}
	return n.ID.String()
}
