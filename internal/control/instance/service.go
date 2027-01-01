package instance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/lease"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/policy"
	"github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

var (
	ErrNotFound  = errors.New("instance: not found")
	ErrForbidden = errors.New("instance: forbidden")
	ErrConflict  = errors.New("instance: lease epoch CAS conflict")
)

// CreateInput creates a new `instances` row.
type CreateInput struct {
	OwnerID      uuid.UUID
	NodeID       *uuid.UUID // optional loose link (zero DB FK!)
	Provider     string
	DesiredState string
	Spec         store.InstanceSpec
	Extra        map[string]any
	StartNow     bool
}

// ListFilter filters GET /v1/instances.
type ListFilter struct {
	OwnerID  *uuid.UUID
	Phase    string
	Provider string
}

// InstanceView is the API representation of an instance.
type InstanceView struct {
	ID           uuid.UUID          `json:"id"`
	OwnerID      uuid.UUID          `json:"ownerId"`
	NodeID       *uuid.UUID         `json:"nodeId,omitempty"`
	Provider     string             `json:"provider"`
	ProviderRef  string             `json:"providerRef"`
	DesiredState string             `json:"desiredState"`
	Phase        string             `json:"phase"`
	LeaseEpoch   int64              `json:"leaseEpoch"`
	Spec         store.InstanceSpec `json:"spec"`
	TunnelBase   string             `json:"tunnelBase"`
	Extra        map[string]any     `json:"extra,omitempty"`
	CreatedAt    time.Time          `json:"createdAt"`
	UpdatedAt    time.Time          `json:"updatedAt"`
}

type pendingSignal struct {
	env       signal.Envelope
	prevBoot  string
	expiresAt time.Time
}

type wakeFlight struct {
	done      chan struct{}
	placement Placement
	err       error
}

// Service manages `instances` lifecycle, single-writer leases + DB CAS epoch fencing,
// Click-to-Wake (`WakeHook`) via loose `instances.node_id` lookup, and archival of linked nodes on delete.
type Service struct {
	db            *gorm.DB
	leases        lease.Store
	providers     *ProviderRegistry
	hosts         *HostRegistry
	mesh          *mesh.Service
	policy        *policy.Engine
	hub           *signal.Hub
	publicBaseURL string
	leaseTTL      time.Duration
	wakeHoldTTL   time.Duration
	wakeRetry     time.Duration
	clk           clock.Clock

	onCloseProxy func(instanceID uuid.UUID)

	mu            sync.Mutex
	activeLeases  map[uuid.UUID]lease.Lease
	inFlightWakes map[uuid.UUID]*wakeFlight
	heldSignals   map[uuid.UUID][]pendingSignal // keyed by target node_id
}

// Config configures instance.Service.
type Config struct {
	DB               *gorm.DB
	Leases           lease.Store
	Hosts            *HostRegistry
	ProviderRegistry *ProviderRegistry
	Providers        map[string]Provider // optional convenience entries registered into ProviderRegistry
	Mesh             *mesh.Service
	Policy           *policy.Engine
	Hub              *signal.Hub
	PublicBaseURL    string
	LeaseTTL         time.Duration
	WakeHoldTTL      time.Duration
	WakeRetry        time.Duration
	Clock            clock.Clock
}

// NewService constructs an instance.Service and registers its WakeHook + OnReady flush on mesh.Service.
func NewService(cfg Config) *Service {
	clk := cfg.Clock
	if clk == nil {
		clk = clock.Real()
	}
	if cfg.LeaseTTL <= 0 {
		cfg.LeaseTTL = 30 * time.Second
	}
	if cfg.WakeHoldTTL <= 0 {
		cfg.WakeHoldTTL = 30 * time.Second
	}
	if cfg.WakeRetry <= 0 {
		cfg.WakeRetry = 1500 * time.Millisecond
	}
	if cfg.Leases == nil {
		cfg.Leases = lease.NewMemoryStore(clk)
	}
	reg := cfg.ProviderRegistry
	if reg == nil {
		reg = NewProviderRegistry()
	}
	for name, prov := range cfg.Providers {
		reg.Register(name, prov)
	}

	s := &Service{
		db:            cfg.DB,
		leases:        cfg.Leases,
		providers:     reg,
		hosts:         cfg.Hosts,
		mesh:          cfg.Mesh,
		policy:        cfg.Policy,
		hub:           cfg.Hub,
		publicBaseURL: strings.TrimRight(strings.TrimSpace(cfg.PublicBaseURL), "/"),
		leaseTTL:      cfg.LeaseTTL,
		wakeHoldTTL:   cfg.WakeHoldTTL,
		wakeRetry:     cfg.WakeRetry,
		clk:           clk,
		activeLeases:  make(map[uuid.UUID]lease.Lease),
		inFlightWakes: make(map[uuid.UUID]*wakeFlight),
		heldSignals:   make(map[uuid.UUID][]pendingSignal),
	}

	if s.mesh != nil {
		s.mesh.SetWakeHook(s.handleWakeHook)
		s.mesh.OnReady(s.handleNodeReady)
	}
	return s
}

// Providers returns the pluggable ProviderRegistry used by this Service.
func (s *Service) Providers() *ProviderRegistry {
	return s.providers
}

// RegisterProvider registers a pluggable compute runtime provider by name.
func (s *Service) RegisterProvider(name string, p Provider) {
	s.providers.Register(name, p)
}

// SetOnCloseProxy installs a callback to immediately sever live proxy streams/WS on instance stop/delete.
func (s *Service) SetOnCloseProxy(fn func(instanceID uuid.UUID)) {
	s.mu.Lock()
	s.onCloseProxy = fn
	s.mu.Unlock()
}

// Hosts returns the fixed-container HostRegistry.
func (s *Service) Hosts() *HostRegistry {
	return s.hosts
}

// Create creates a new instance row with normalized technical spec and optional immediate start.
func (s *Service) Create(ctx context.Context, p auth.Principal, in CreateInput) (InstanceView, error) {
	ownerID := in.OwnerID
	if ownerID == uuid.Nil {
		ownerID = p.UserID
	}
	if ownerID != p.UserID && !p.IsAdmin() {
		return InstanceView{}, ErrForbidden
	}
	provider := strings.TrimSpace(in.Provider)
	if provider == "" {
		provider = store.ProviderSandboxSlot
	}
	if _, ok := s.providers.Get(provider); !ok {
		return InstanceView{}, fmt.Errorf("%w: %s", ErrUnsupportedProvider, provider)
	}
	desired := strings.TrimSpace(in.DesiredState)
	if desired == "" {
		desired = store.DesiredRunning
	}
	if desired != store.DesiredRunning && desired != store.DesiredStopped {
		return InstanceView{}, fmt.Errorf("invalid desired_state %q", desired)
	}

	in.Spec.Normalize()
	specJSON, _ := json.Marshal(in.Spec)
	extraJSON := datatypes.JSON([]byte("{}"))
	if len(in.Extra) > 0 {
		raw, _ := json.Marshal(in.Extra)
		extraJSON = datatypes.JSON(raw)
	}

	phase := store.PhasePending
	if desired == store.DesiredRunning && !in.StartNow {
		phase = store.PhaseSuspended
	} else if desired == store.DesiredStopped {
		phase = store.PhaseStopped
	}

	inst := store.Instance{
		BaseModel: store.BaseModel{
			CreatedBy: &p.UserID,
			UpdatedBy: &p.UserID,
			Extra:     extraJSON,
		},
		OwnerID:      ownerID,
		NodeID:       in.NodeID,
		Provider:     provider,
		DesiredState: desired,
		Phase:        phase,
		LeaseEpoch:   1,
		Spec:         datatypes.JSON(specJSON),
	}
	if err := s.db.WithContext(ctx).Create(&inst).Error; err != nil {
		return InstanceView{}, err
	}
	if inst.NodeID != nil && s.mesh != nil && phase == store.PhaseSuspended {
		_ = s.mesh.SetPresence(ctx, *inst.NodeID, "suspended", "")
	}
	if in.StartNow && desired == store.DesiredRunning {
		return s.Start(ctx, p, inst.ID)
	}
	return s.toView(inst), nil
}

// Get fetches an instance by UUID with policy check.
func (s *Service) Get(ctx context.Context, p auth.Principal, id uuid.UUID) (InstanceView, error) {
	inst, err := s.load(ctx, id)
	if err != nil {
		return InstanceView{}, err
	}
	if err := s.authorize(ctx, p, inst, "lifecycle"); err != nil {
		return InstanceView{}, err
	}
	return s.toView(inst), nil
}

// List returns instances visible to caller.
func (s *Service) List(ctx context.Context, p auth.Principal, f ListFilter) ([]InstanceView, error) {
	tx := s.db.WithContext(ctx).Model(&store.Instance{})
	if f.OwnerID != nil {
		tx = tx.Where("owner_id = ?", *f.OwnerID)
	}
	if f.Phase != "" {
		tx = tx.Where("phase = ?", f.Phase)
	}
	if f.Provider != "" {
		tx = tx.Where("provider = ?", f.Provider)
	}
	var rows []store.Instance
	if err := tx.Order("created_at DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]InstanceView, 0, len(rows))
	for _, inst := range rows {
		if !p.IsAdmin() && inst.OwnerID != p.UserID {
			if err := s.authorize(ctx, p, inst, "lifecycle"); err != nil {
				continue
			}
		}
		out = append(out, s.toView(inst))
	}
	return out, nil
}

// Start boots or wakes an instance on its provider with single-writer lease + CAS lease_epoch fencing.
func (s *Service) Start(ctx context.Context, p auth.Principal, id uuid.UUID) (InstanceView, error) {
	inst, err := s.load(ctx, id)
	if err != nil {
		return InstanceView{}, err
	}
	if err := s.authorizeAny(ctx, p, inst, ActionStart, ActionLifecycle); err != nil {
		return InstanceView{}, err
	}
	_, updated, err := s.ensureRunning(ctx, p.UserID, inst)
	if err != nil {
		return InstanceView{}, err
	}
	return s.toView(updated), nil
}

// Suspend suspends the running slot while keeping desired_state='running' so Click-to-Wake works.
func (s *Service) Suspend(ctx context.Context, p auth.Principal, id uuid.UUID) (InstanceView, error) {
	inst, err := s.load(ctx, id)
	if err != nil {
		return InstanceView{}, err
	}
	if err := s.authorizeAny(ctx, p, inst, ActionSuspend, ActionLifecycle); err != nil {
		return InstanceView{}, err
	}
	if prov, ok := s.providers.Get(inst.Provider); ok && inst.ProviderRef != "" {
		if err := prov.Suspend(ctx, inst); err != nil {
			return InstanceView{}, err
		}
	}
	s.releaseLease(ctx, id)
	s.closeProxy(id)

	if err := s.db.WithContext(ctx).Model(&inst).Updates(map[string]any{
		"phase":      store.PhaseSuspended,
		"updated_by": p.UserID,
		"updated_at": s.clk.Now().UTC(),
	}).Error; err != nil {
		return InstanceView{}, err
	}
	inst.Phase = store.PhaseSuspended
	if inst.NodeID != nil && s.mesh != nil {
		_ = s.mesh.SetPresence(ctx, *inst.NodeID, "suspended", "")
	}
	return s.toView(inst), nil
}

// Stop stops the instance and sets desired_state='stopped' and phase='stopped'.
func (s *Service) Stop(ctx context.Context, p auth.Principal, id uuid.UUID) (InstanceView, error) {
	inst, err := s.load(ctx, id)
	if err != nil {
		return InstanceView{}, err
	}
	if err := s.authorizeAny(ctx, p, inst, ActionStop, ActionLifecycle); err != nil {
		return InstanceView{}, err
	}
	if prov, ok := s.providers.Get(inst.Provider); ok && inst.ProviderRef != "" {
		if err := prov.Stop(ctx, inst); err != nil {
			return InstanceView{}, err
		}
	}
	s.releaseLease(ctx, id)
	s.closeProxy(id)

	if err := s.db.WithContext(ctx).Model(&inst).Updates(map[string]any{
		"desired_state": store.DesiredStopped,
		"phase":         store.PhaseStopped,
		"updated_by":    p.UserID,
		"updated_at":    s.clk.Now().UTC(),
	}).Error; err != nil {
		return InstanceView{}, err
	}
	inst.DesiredState = store.DesiredStopped
	inst.Phase = store.PhaseStopped
	if inst.NodeID != nil && s.mesh != nil {
		_ = s.mesh.SetPresence(ctx, *inst.NodeID, "offline", "")
	}
	return s.toView(inst), nil
}

// Delete destroys an instance:
//  1. Severs all live proxy connections (<2s target) and revokes slot on supervisor.
//  2. Marks any loosely linked `nodes` row status='archived' (NEVER hard-deletes `nodes`!).
//  3. Releases lease and removes the `instances` row.
func (s *Service) Delete(ctx context.Context, p auth.Principal, id uuid.UUID) error {
	inst, err := s.load(ctx, id)
	if err != nil {
		return err
	}
	if err := s.authorizeAny(ctx, p, inst, ActionDelete, ActionLifecycle); err != nil {
		return err
	}

	s.closeProxy(id)
	if prov, ok := s.providers.Get(inst.Provider); ok && inst.ProviderRef != "" {
		_ = prov.Revoke(ctx, inst)
	}
	s.releaseLease(ctx, id)

	// CRITICAL INVARIANT: Archive the associated node instead of hard-deleting it!
	if inst.NodeID != nil && s.mesh != nil {
		_, _ = s.mesh.ArchiveNode(ctx, p.UserID, true, *inst.NodeID)
	}
	return s.db.WithContext(ctx).Delete(&store.Instance{}, "id = ?", id).Error
}

// ResolveOrWakeForProxy authorizes compute:proxy, auto-wakes a suspended instance
// (singleflight) when desired_state='running', and returns the supervisor proxy base URL.
func (s *Service) ResolveOrWakeForProxy(ctx context.Context, p auth.Principal, id uuid.UUID) (string, error) {
	inst, err := s.load(ctx, id)
	if err != nil {
		return "", err
	}
	if err := s.authorize(ctx, p, inst, ActionProxy); err != nil {
		return "", err
	}
	prov, ok := s.providers.Get(inst.Provider)
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrUnsupportedProvider, inst.Provider)
	}
	if inst.Phase == store.PhaseRunning && inst.ProviderRef != "" {
		if base, err := prov.ResolveProxyBase(inst); err == nil {
			return base, nil
		}
	}
	if inst.DesiredState != store.DesiredRunning {
		return "", fmt.Errorf("instance is stopped (desired_state=%s)", inst.DesiredState)
	}
	pl, err := s.wakeSingleflight(ctx, p.UserID, inst)
	if err != nil {
		return "", err
	}
	return pl.ProxyBase, nil
}

// ensureRunning acquires a single-writer lease, increments instances.lease_epoch via DB CAS,
// boots the slot on the provider, and updates provider_ref + phase='running'.
func (s *Service) ensureRunning(ctx context.Context, actorID uuid.UUID, inst store.Instance) (Placement, store.Instance, error) {
	prov, ok := s.providers.Get(inst.Provider)
	if !ok {
		return Placement{}, store.Instance{}, fmt.Errorf("%w: %s", ErrUnsupportedProvider, inst.Provider)
	}

	holder := "control-" + store.NewUUIDv7().String()[:8]
	l, err := s.leases.Acquire(ctx, "instance:"+inst.ID.String(), holder, s.leaseTTL)
	if err != nil {
		return Placement{}, store.Instance{}, err
	}

	// CAS bump lease_epoch in PostgreSQL/SQLite to prevent split-brain.
	nextEpoch := inst.LeaseEpoch + 1
	if int64(l.Epoch) > nextEpoch {
		nextEpoch = int64(l.Epoch)
	}
	res := s.db.WithContext(ctx).Model(&store.Instance{}).
		Where("id = ? AND lease_epoch = ?", inst.ID, inst.LeaseEpoch).
		Updates(map[string]any{
			"desired_state": store.DesiredRunning,
			"lease_epoch":   nextEpoch,
			"updated_by":    actorID,
			"updated_at":    s.clk.Now().UTC(),
		})
	if res.Error != nil {
		_ = s.leases.Release(ctx, l)
		return Placement{}, store.Instance{}, res.Error
	}
	if res.RowsAffected == 0 {
		_ = s.leases.Release(ctx, l)
		return Placement{}, store.Instance{}, ErrConflict
	}
	inst.LeaseEpoch = nextEpoch
	inst.DesiredState = store.DesiredRunning

	spec, err := inst.ParseSpec()
	if err != nil {
		_ = s.leases.Release(ctx, l)
		return Placement{}, store.Instance{}, err
	}

	pl, err := prov.Start(ctx, inst, spec, nextEpoch)
	if err != nil {
		_ = s.leases.Release(ctx, l)
		_ = s.db.WithContext(ctx).Model(&inst).Updates(map[string]any{
			"phase":      store.PhaseError,
			"updated_at": s.clk.Now().UTC(),
		}).Error
		return Placement{}, store.Instance{}, err
	}

	if err := s.db.WithContext(ctx).Model(&inst).Updates(map[string]any{
		"provider_ref": pl.ProviderRef,
		"phase":        store.PhaseRunning,
		"updated_by":   actorID,
		"updated_at":   s.clk.Now().UTC(),
	}).Error; err != nil {
		return Placement{}, store.Instance{}, err
	}
	inst.ProviderRef = pl.ProviderRef
	inst.Phase = store.PhaseRunning

	s.mu.Lock()
	s.activeLeases[inst.ID] = l
	s.mu.Unlock()

	return pl, inst, nil
}

func (s *Service) wakeSingleflight(ctx context.Context, actorID uuid.UUID, inst store.Instance) (Placement, error) {
	s.mu.Lock()
	if fl, ok := s.inFlightWakes[inst.ID]; ok {
		s.mu.Unlock()
		select {
		case <-fl.done:
			return fl.placement, fl.err
		case <-ctx.Done():
			return Placement{}, ctx.Err()
		}
	}
	fl := &wakeFlight{done: make(chan struct{})}
	s.inFlightWakes[inst.ID] = fl
	s.mu.Unlock()

	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.inFlightWakes, inst.ID)
			s.mu.Unlock()
			close(fl.done)
		}()
		wctx, cancel := context.WithTimeout(context.Background(), s.wakeHoldTTL)
		defer cancel()
		fresh, err := s.load(wctx, inst.ID)
		if err != nil {
			fl.err = err
			return
		}
		pl, _, err := s.ensureRunning(wctx, actorID, fresh)
		fl.placement = pl
		fl.err = err
	}()

	select {
	case <-fl.done:
		return fl.placement, fl.err
	case <-ctx.Done():
		return Placement{}, ctx.Err()
	}
}

// handleWakeHook intercepts signals to offline/suspended nodes loosely linked to instances.node_id.
func (s *Service) handleWakeHook(ctx context.Context, target store.Node, env signal.Envelope) (mesh.WakeResult, error) {
	var inst store.Instance
	err := s.db.WithContext(ctx).Where("node_id = ?", target.ID).First(&inst).Error
	if err != nil {
		// Not linked to any compute instance — let normal signaling proceed.
		return mesh.WakeResult{Handled: false}, nil
	}
	if inst.DesiredState != store.DesiredRunning {
		return mesh.WakeResult{
			Handled:  true,
			Rejected: true,
			Reason:   "instance_stopped",
		}, nil
	}

	prevBoot := s.mesh.GetPresence(ctx, target.ID).BootID
	now := s.clk.Now().UTC()
	s.mu.Lock()
	s.heldSignals[target.ID] = append(s.heldSignals[target.ID], pendingSignal{
		env:       env,
		prevBoot:  prevBoot,
		expiresAt: now.Add(s.wakeHoldTTL),
	})
	s.mu.Unlock()

	_ = s.mesh.SetPresence(ctx, target.ID, "waking", prevBoot)

	// Launch async singleflight wake so signaling HTTP returns 202 Accepted immediately!
	go func() {
		wctx, cancel := context.WithTimeout(context.Background(), s.wakeHoldTTL)
		defer cancel()
		_, _ = s.wakeSingleflight(wctx, inst.OwnerID, inst)
	}()

	return mesh.WakeResult{
		Handled:    true,
		Waking:     true,
		RetryAfter: s.wakeRetry,
	}, nil
}

// handleNodeReady flushes any held Click-to-Wake signals once the woken node reports /ready
// with a fresh boot_id.
func (s *Service) handleNodeReady(ctx context.Context, ev mesh.ReadyEvent) {
	s.mu.Lock()
	held := s.heldSignals[ev.NodeID]
	delete(s.heldSignals, ev.NodeID)
	s.mu.Unlock()

	if len(held) == 0 || s.hub == nil {
		return
	}
	now := s.clk.Now().UTC()
	var remaining []pendingSignal
	for _, p := range held {
		if !now.Before(p.expiresAt) {
			continue
		}
		if p.prevBoot != "" && ev.BootID == p.prevBoot {
			remaining = append(remaining, p)
			continue
		}
		p.env.TargetBootID = ev.BootID
		_ = s.hub.Publish(ctx, ev.NodeID, p.env)
	}
	if len(remaining) > 0 {
		s.mu.Lock()
		s.heldSignals[ev.NodeID] = append(remaining, s.heldSignals[ev.NodeID]...)
		s.mu.Unlock()
	}
}

func (s *Service) load(ctx context.Context, id uuid.UUID) (store.Instance, error) {
	var inst store.Instance
	if err := s.db.WithContext(ctx).First(&inst, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return store.Instance{}, ErrNotFound
		}
		return store.Instance{}, err
	}
	return inst, nil
}

func (s *Service) authorize(ctx context.Context, p auth.Principal, inst store.Instance, action string) error {
	if p.IsAdmin() {
		return nil
	}
	dec, err := s.policy.Evaluate(ctx, policy.EvalRequest{
		SubjectID:    p.UserID,
		Domain:       PolicyDomain,
		ResourceType: store.PolicyResourceInstance,
		ResourceID:   inst.ID.String(),
		OwnerID:      inst.OwnerID,
		Action:       action,
	})
	if err != nil {
		return err
	}
	if !dec.Allowed {
		return fmt.Errorf("%w: %s", ErrForbidden, dec.Reason)
	}
	return nil
}

func (s *Service) authorizeAny(ctx context.Context, p auth.Principal, inst store.Instance, actions ...string) error {
	if p.IsAdmin() {
		return nil
	}
	var allowed bool
	var lastReason string
	for _, action := range actions {
		dec, err := s.policy.Evaluate(ctx, policy.EvalRequest{
			SubjectID:    p.UserID,
			Domain:       PolicyDomain,
			ResourceType: store.PolicyResourceInstance,
			ResourceID:   inst.ID.String(),
			OwnerID:      inst.OwnerID,
			Action:       action,
		})
		if err != nil {
			return err
		}
		if dec.ExplicitDeny {
			return fmt.Errorf("%w: %s", ErrForbidden, dec.Reason)
		}
		if dec.Allowed {
			allowed = true
		} else {
			lastReason = dec.Reason
		}
	}
	if !allowed {
		return fmt.Errorf("%w: %s", ErrForbidden, lastReason)
	}
	return nil
}

func (s *Service) releaseLease(ctx context.Context, id uuid.UUID) {
	s.mu.Lock()
	l, ok := s.activeLeases[id]
	delete(s.activeLeases, id)
	s.mu.Unlock()
	if ok {
		_ = s.leases.Release(ctx, l)
	}
}

func (s *Service) closeProxy(id uuid.UUID) {
	s.mu.Lock()
	fn := s.onCloseProxy
	s.mu.Unlock()
	if fn != nil {
		fn(id)
	}
}

func (s *Service) toView(inst store.Instance) InstanceView {
	spec, _ := inst.ParseSpec()
	tunnel := "/v1/instances/" + inst.ID.String() + "/proxy"
	if s.publicBaseURL != "" {
		tunnel = s.publicBaseURL + tunnel
	}
	return InstanceView{
		ID:           inst.ID,
		OwnerID:      inst.OwnerID,
		NodeID:       inst.NodeID,
		Provider:     inst.Provider,
		ProviderRef:  inst.ProviderRef,
		DesiredState: inst.DesiredState,
		Phase:        inst.Phase,
		LeaseEpoch:   inst.LeaseEpoch,
		Spec:         spec,
		TunnelBase:   tunnel,
		Extra:        inst.ExtraMap(),
		CreatedAt:    inst.CreatedAt,
		UpdatedAt:    inst.UpdatedAt,
	}
}
