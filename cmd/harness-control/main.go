// Command harness-control is the stateless, horizontally scalable unified
// control center (Stage 3): Mesh node registry / signaling / ICE+Relay,
// sandbox scheduling with dual-lock drift, Click-to-Wake via signal
// interception, KEDA watermark autoscaling and pluggable AuthProvider.
//
// Wiring order (see ARCHITECTURE_DIRECTORY.md §3.3 and docs/architecture/08 §5):
//
//  1. config            load configuration
//  2. auth.Provider     builtin | oidc | jwt-jwks | introspect
//  3. persist/*         storage adapters implementing domain Repository ports
//  4. lease             single-writer leases + fencing epoch
//  5. mesh, ice, grant  node registry, TURN/Relay credentials, share grants
//  6. signal + wake     signal hub; wake.Coordinator installed as signal.Interceptor
//  7. scheduler         RuntimeBackend(SharedPool via pkg/sdk/supervisorv1 | AgentSandbox)
//  8. autoscale         KEDA metrics-api endpoint + pod-deletion-cost writer
//  9. webhook           signed outbound events
//
// 10. api + compat      /v1/* northbound router and legacy wire-protocol prefixes
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/api"
	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/autoscale"
	"github.com/harness-sandbox/harness-sandbox/internal/control/compat"
	"github.com/harness-sandbox/harness-sandbox/internal/control/config"
	"github.com/harness-sandbox/harness-sandbox/internal/control/console"
	"github.com/harness-sandbox/harness-sandbox/internal/control/grant"
	"github.com/harness-sandbox/harness-sandbox/internal/control/ice"
	"github.com/harness-sandbox/harness-sandbox/internal/control/lease"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/persist/memory"
	"github.com/harness-sandbox/harness-sandbox/internal/control/scheduler"
	ctlsignal "github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/control/wake"
	"github.com/harness-sandbox/harness-sandbox/internal/control/webhook"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/lifecycle"
	pkgmetrics "github.com/harness-sandbox/harness-sandbox/internal/pkg/metrics"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/controlv1"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(logger); err != nil {
		logger.Error("harness-control exited with error", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	// 1. Load configuration.
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	clk := clock.Real()
	rev := secret.NewRevealer()
	reg := pkgmetrics.NewRegistry()

	// 2. AuthProvider.
	authProvider, pairingSvc, err := buildAuthProvider(cfg.Auth, clk, rev)
	if err != nil {
		return fmt.Errorf("init auth: %w", err)
	}

	// 3 & 4. Persistence store + single-writer leases (Redis when REDIS_ADDR / HARNESS_CONTROL_REDIS_URL is set).
	var storeOpts []memory.Option
	storeOpts = append(storeOpts, memory.WithClock(clk))
	if snapPath := os.Getenv("HARNESS_CONTROL_SNAPSHOT_FILE"); snapPath != "" {
		storeOpts = append(storeOpts, memory.WithSnapshotFile(snapPath))
	}
	store, err := memory.NewStore(storeOpts...)
	if err != nil {
		return fmt.Errorf("init persist store: %w", err)
	}

	var (
		leaseStore    lease.Store        = store.LeaseStoreAdapter()
		leaseLocker   lease.Locker       = store
		presenceStore mesh.PresenceStore = store.PresenceStoreAdapter()
		redisMgr      *lease.RedisManager
	)
	if redisAddr := strings.TrimSpace(cfg.Persist.RedisURL); redisAddr != "" {
		redisCfg := lease.RedisConfig{
			Addr:      redisAddr,
			Password:  strings.TrimSpace(os.Getenv("REDIS_PASSWORD")),
			KeyPrefix: strings.TrimSpace(os.Getenv("HARNESS_CONTROL_REDIS_PREFIX")),
			Clock:     clk,
		}
		if rawDB := strings.TrimSpace(os.Getenv("REDIS_DB")); rawDB != "" {
			if dbIdx, parseErr := strconv.Atoi(rawDB); parseErr == nil && dbIdx >= 0 {
				redisCfg.DB = dbIdx
			}
		}
		redisMgr, err = lease.NewRedisManager(redisCfg)
		if err != nil {
			return fmt.Errorf("init redis lease manager: %w", err)
		}
		pingCtx, pingCancel := context.WithTimeout(context.Background(), 5*time.Second)
		pingErr := redisMgr.Ping(pingCtx)
		pingCancel()
		if pingErr != nil {
			_ = redisMgr.Close()
			return fmt.Errorf("ping redis lease store: %w", pingErr)
		}
		defer redisMgr.Close()
		leaseStore = redisMgr
		leaseLocker = redisMgr
		presenceStore = &redisPresenceAdapter{mgr: redisMgr}
		logger.Info("enabled redis distributed lease & presence driver")
	}

	// 9. Outbound webhook dispatcher (initialized early so hooks can emit events).
	webhookDisp, err := buildWebhookDispatcher(cfg.Webhooks, clk, rev)
	if err != nil {
		return fmt.Errorf("init webhook: %w", err)
	}

	// 5. Grant, ICE, Mesh.
	grantSigner, err := grant.NewEd25519Signer(nil, nil, clk)
	if err != nil {
		return fmt.Errorf("init grant signer: %w", err)
	}
	var grantOpts []grant.ServiceOption
	if cfg.Policy.AllowImplicitServiceAccess {
		grantOpts = append(grantOpts, grant.WithAllowImplicitServiceAccess(true))
	}
	if cfg.Policy.WebhookURL != "" {
		var policySec secret.Secret
		if cfg.Policy.WebhookSecretFile != "" {
			raw, rerr := os.ReadFile(cfg.Policy.WebhookSecretFile)
			if rerr != nil {
				return fmt.Errorf("read policy webhook secret: %w", rerr)
			}
			policySec = rev.FromBytes([]byte(strings.TrimSpace(string(raw))))
		}
		whAuthz, werr := grant.NewPolicyWebhookAuthorizer(grant.PolicyWebhookConfig{
			URL:                  cfg.Policy.WebhookURL,
			Secret:               policySec,
			Revealer:             rev,
			Timeout:              cfg.Policy.WebhookTimeout,
			SWRWindow:            cfg.Policy.WebhookSWRWindow,
			AllowPrivateNetworks: cfg.Policy.WebhookAllowPrivate,
			AllowedCIDRs:         cfg.Policy.WebhookAllowedCIDRs,
			Clock:                clk,
		})
		if werr != nil {
			return fmt.Errorf("init policy webhook authorizer: %w", werr)
		}
		grantOpts = append(grantOpts, grant.WithPolicyWebhook(whAuthz))
		logger.Info("enabled L3 real-time policy webhook authorizer", "url", cfg.Policy.WebhookURL)
	}
	grantSvc := grant.NewService(store.GrantRepositoryAdapter(), grantSigner, clk, grantOpts...)

	iceIssuer := buildICEIssuer(cfg.ICE, clk, rev)

	meshReg := mesh.NewRegistry(
		store,
		presenceStore,
		leaseLocker,
		mesh.WithClock(clk),
		mesh.WithSharedNodeLister(grantSvc),
		mesh.WithPrincipalSharedNodeLister(&grantMeshBridge{grants: grantSvc}),
		mesh.WithStateHook(func(ctx context.Context, node mesh.Node, prev mesh.Presence) {
			emitMeshWebhook(ctx, webhookDisp, node, prev)
		}),
	)

	// 6. Signal hub & router.
	hub, err := buildSignalHub(cfg, clk, rev)
	if err != nil {
		return fmt.Errorf("init signal hub: %w", err)
	}
	if wsHub, ok := hub.(*ctlsignal.EmbeddedWSHub); ok {
		meshReg.SetDeleteHook(func(ctx context.Context, node mesh.Node) {
			wsHub.Disconnect(node.Key, 1008)
			_, _ = grantSvc.RevokeByResource(ctx, node.Key)
		})
		meshReg.SetBanHook(func(_ context.Context, node mesh.Node) {
			if node.Banned {
				wsHub.Disconnect(node.Key, 1008)
			}
		})
	} else {
		meshReg.SetDeleteHook(func(ctx context.Context, node mesh.Node) {
			_, _ = grantSvc.RevokeByResource(ctx, node.Key)
		})
	}
	sigRouter := ctlsignal.NewRouter(
		meshReg,
		hub,
		ctlsignal.WithClock(clk),
		ctlsignal.WithAccessChecker(&grantSignalBridge{grants: grantSvc, mesh: meshReg}),
	)

	// 7. Scheduler + Supervisor pool.
	supPool := scheduler.NewSupervisorPool(clk)
	var supBearer secret.Secret
	if keyFile := os.Getenv("HARNESS_CONTROL_SUPERVISOR_TOKEN_FILE"); keyFile != "" {
		if raw, rerr := os.ReadFile(keyFile); rerr == nil {
			supBearer = rev.FromBytes([]byte(strings.TrimSpace(string(raw))))
		}
	}
	clientFactory := scheduler.NewHTTPClientFactory(nil, supBearer, rev)
	sharedBackend := scheduler.NewSharedPoolBackend(scheduler.BackendSharedPool, supPool, clientFactory, scheduler.NewBinPacker(), clk)
	agentBackend := scheduler.NewSharedPoolBackend(scheduler.BackendAgentSandbox, supPool, clientFactory, scheduler.NewBinPacker(), clk)

	sched := scheduler.NewScheduler(scheduler.Deps{
		Repo:   store,
		Leases: leaseStore,
		Backends: map[scheduler.BackendKind]scheduler.RuntimeBackend{
			scheduler.BackendSharedPool:   sharedBackend,
			scheduler.BackendAgentSandbox: agentBackend,
		},
		Mesh:     meshReg,
		Clock:    clk,
		LeaseTTL: cfg.Scheduler.LeaseTTL,
		OnStateChange: func(ctx context.Context, in scheduler.Intent, st supervisorv1.SlotState, pl *scheduler.Placement) {
			emitSandboxWebhook(ctx, webhookDisp, in, st, pl)
		},
	})

	// 6b. Wake Coordinator installed as signal.Interceptor.
	wakeCoord := wake.NewCoordinator(wake.Config{
		Pending:    store,
		Mesh:       meshReg,
		Scheduler:  sched,
		Router:     sigRouter,
		Clock:      clk,
		HoldTTL:    cfg.WakeHoldTTL,
		RetryAfter: cfg.WakeRetryAfter,
		OnWakeFailed: func(ctx context.Context, target ids.NodeKey, sandboxID ids.SandboxID, reason string) {
			data, _ := json.Marshal(map[string]string{"reason": reason})
			_ = webhookDisp.Emit(ctx, controlv1.WebhookEvent{
				Type:    controlv1.EventSandboxWakeFailed,
				Owner:   controlv1.Owner{TenantID: string(target.Owner.TenantID), UserID: string(target.Owner.UserID)},
				Subject: string(sandboxID),
				Data:    data,
			})
		},
	})
	sigRouter.SetInterceptor(wakeCoord)

	// 8. Autoscale calculator + scheduler snapshot source adapter.
	calc := autoscale.NewCalculator()
	scaleSrc := &schedulerScaleSource{sched: sched, clk: clk}

	// 10. API server + compat mounter.
	apiOpts := []api.Option{
		api.WithWakeHelper(wakeCoord),
		api.WithSupervisorPool(supPool),
		api.WithSupervisorBearer(supBearer, rev),
		api.WithPairing(pairingSvc),
		api.WithPublicBaseURL(cfg.PublicBaseURL),
	}
	if cfg.ConsoleEnabled {
		apiOpts = append(apiOpts, api.WithConsole(console.Handler()))
	}
	apiSrv := api.NewServer(api.Deps{
		Auth:      authProvider,
		Mesh:      meshReg,
		ICE:       iceIssuer,
		Grants:    grantSvc,
		Signal:    sigRouter,
		Hub:       hub,
		Scheduler: sched,
		Scaler:    calc,
		ScaleSrc:  scaleSrc,
		Watermark: autoscale.Watermark{
			MinWarmSlots:           cfg.Autoscale.MinWarmSlots,
			TargetUtilization:      cfg.Autoscale.TargetUtilization,
			ScaleDownStabilization: cfg.Autoscale.ScaleDownStabilization,
		},
		Metrics: reg,
	}, apiOpts...)
	sched.SetOnRevoke(func(id ids.SandboxID) {
		apiSrv.CloseProxyConnections(id)
	})
	sched.SetOnRevokeNode(func(ctx context.Context, nodeKey ids.NodeKey) {
		if wsHub, ok := hub.(*ctlsignal.EmbeddedWSHub); ok {
			wsHub.Disconnect(nodeKey, 1008)
		}
		_, _ = grantSvc.RevokeByResource(ctx, nodeKey)
	})

	topMux := http.NewServeMux()
	topMux.Handle("/", apiSrv.Handler())
	if len(cfg.CompatPrefixes) > 0 {
		mounter := compat.NewMounter(logger)
		if err := mounter.Mount(topMux, apiSrv.MeshHandler(), compat.Options{
			Prefixes: cfg.CompatPrefixes,
		}); err != nil {
			return fmt.Errorf("mount compat prefixes: %w", err)
		}
	}

	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           topMux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	grp := lifecycle.NewGroup()
	grp.Add(&runnerComponent{name: "webhook", run: webhookDisp.Run})
	grp.Add(&runnerComponent{name: "wake", run: wakeCoord.Run})
	grp.Add(&httpComponent{server: httpServer, logger: logger})

	logger.Info("starting harness-control", "listen", cfg.ListenAddr, "auth", cfg.Auth.Kind, "compat", cfg.CompatPrefixes)
	return grp.Run(ctx)
}

func buildAuthProvider(cfg config.AuthConfig, clk clock.Clock, rev secret.Revealer) (auth.Provider, api.PairingService, error) {
	switch auth.Kind(cfg.Kind) {
	case auth.KindBuiltin:
		bp, err := auth.NewBuiltinProvider(auth.WithClock(clk), auth.WithRevealer(rev))
		if err != nil {
			return nil, nil, err
		}
		if cfg.APIKeysFile != "" {
			if err := bp.LoadAPIKeysFile(cfg.APIKeysFile); err != nil {
				return nil, nil, err
			}
		}
		return bp, bp, nil
	case auth.KindJWTJWKS, auth.KindOIDC:
		return auth.NewJWKSProvider(auth.JWKSConfig{
			Kind:          auth.Kind(cfg.Kind),
			JWKSURL:       cfg.JWKSURL,
			OIDCIssuer:    cfg.OIDCIssuer,
			TenantClaim:   cfg.TenantClaim,
			UserClaim:     cfg.UserClaim,
			DefaultTenant: cfg.DefaultTenant,
			CacheTTL:      cfg.CacheTTL,
			Clock:         clk,
		}), nil, nil
	case auth.KindIntrospect:
		return auth.NewIntrospectProvider(auth.IntrospectConfig{
			Endpoint:      cfg.IntrospectURL,
			CacheTTL:      cfg.CacheTTL,
			TenantClaim:   cfg.TenantClaim,
			UserClaim:     cfg.UserClaim,
			DefaultTenant: cfg.DefaultTenant,
			Clock:         clk,
		}), nil, nil
	default:
		return nil, nil, fmt.Errorf("unsupported auth kind %q", cfg.Kind)
	}
}

func buildICEIssuer(cfg config.ICEConfig, clk clock.Clock, rev secret.Revealer) ice.Issuer {
	var secSrc ice.SecretSource
	if cfg.TURNSecretFile != "" {
		secSrc = ice.NewFileSecretSource(cfg.TURNSecretFile, rev)
	}
	var relays []ice.RelayService
	if len(cfg.RelayMultiaddrs) > 0 {
		relays = append(relays, ice.RelayService{ID: "default", Multiaddrs: cfg.RelayMultiaddrs})
	}
	return ice.NewIssuer(ice.IssuerConfig{
		TURNURLs:     cfg.TURNURLs,
		Relays:       relays,
		SecretSource: secSrc,
		Revealer:     rev,
		Clock:        clk,
		DefaultTTL:   cfg.CredentialTTL,
	})
}

func buildSignalHub(cfg config.Config, clk clock.Clock, rev secret.Revealer) (ctlsignal.Hub, error) {
	if cfg.Signal.Backend == string(ctlsignal.BackendCentrifugo) {
		return ctlsignal.NewCentrifugoHub(ctlsignal.CentrifugoConfig{
			APIURL:      cfg.Signal.CentrifugoURL,
			PublicWSURL: cfg.Signal.CentrifugoURL,
			Revealer:    rev,
			Clock:       clk,
		}), nil
	}
	wsURL := strings.Replace(cfg.PublicBaseURL, "https://", "wss://", 1)
	wsURL = strings.Replace(wsURL, "http://", "ws://", 1)
	wsURL = strings.TrimRight(wsURL, "/") + "/v1/signal/ws"
	return ctlsignal.NewEmbeddedWSHub(ctlsignal.WSHubConfig{
		PublicWSURL: wsURL,
		Revealer:    rev,
		Clock:       clk,
	})
}

func buildWebhookDispatcher(targets []config.WebhookTarget, clk clock.Clock, rev secret.Revealer) (*webhook.AsyncDispatcher, error) {
	out := make([]webhook.Target, 0, len(targets))
	for _, t := range targets {
		var sec secret.Secret
		if t.SecretFile != "" {
			raw, err := os.ReadFile(t.SecretFile)
			if err != nil {
				return nil, fmt.Errorf("read webhook secret %s: %w", t.SecretFile, err)
			}
			sec = rev.FromBytes([]byte(strings.TrimSpace(string(raw))))
		}
		evTypes := make([]controlv1.WebhookEventType, 0, len(t.Events))
		for _, e := range t.Events {
			evTypes = append(evTypes, controlv1.WebhookEventType(e))
		}
		out = append(out, webhook.Target{URL: t.URL, Secret: sec, Events: evTypes})
	}
	return webhook.NewDispatcher(webhook.DispatcherConfig{
		Targets:  out,
		Revealer: rev,
		Clock:    clk,
	}), nil
}

type grantMeshBridge struct {
	grants *grant.DefaultService
}

func (b *grantMeshBridge) SharedNodesForPrincipal(ctx context.Context, p auth.Principal, candidates []mesh.Node) ([]ids.NodeKey, error) {
	descs := make([]grant.ResourceDesc, 0, len(candidates))
	for _, n := range candidates {
		descs = append(descs, grant.ResourceDesc{
			NodeKey:      n.Key,
			ExternalID:   n.ExternalID,
			Kind:         string(n.Kind),
			Labels:       n.Labels,
			Capabilities: n.Capabilities,
			Banned:       n.Banned,
		})
	}
	return b.grants.SharedNodesForPrincipal(ctx, p, descs)
}

type grantSignalBridge struct {
	grants *grant.DefaultService
	mesh   mesh.Registry
}

func (b *grantSignalBridge) CanSignal(ctx context.Context, caller ids.Owner, target ids.NodeKey) (bool, error) {
	dec, err := b.grants.CheckAccess(ctx, caller, target)
	if err != nil {
		return false, err
	}
	return dec.Allowed, nil
}

func (b *grantSignalBridge) CanSignalPrincipal(ctx context.Context, p auth.Principal, target mesh.Node) (bool, error) {
	dec, err := b.grants.CheckAccessPrincipal(ctx, p, grant.ResourceDesc{
		NodeKey:      target.Key,
		ExternalID:   target.ExternalID,
		Kind:         string(target.Kind),
		Labels:       target.Labels,
		Capabilities: target.Capabilities,
		Banned:       target.Banned,
	})
	if err != nil {
		return false, err
	}
	return dec.Allowed, nil
}

func (b *grantSignalBridge) ResolveSharedTarget(ctx context.Context, caller ids.Owner, targetNodeID ids.NodeID) (ids.NodeKey, bool, error) {
	keys, err := b.grants.SharedNodesFor(ctx, caller)
	if err != nil {
		return ids.NodeKey{}, false, err
	}
	for _, k := range keys {
		if k.NodeID == targetNodeID {
			return k, true, nil
		}
	}
	return ids.NodeKey{}, false, nil
}

func (b *grantSignalBridge) ResolveSharedTargetPrincipal(ctx context.Context, p auth.Principal, targetNodeID ids.NodeID) (ids.NodeKey, bool, error) {
	if b.mesh != nil {
		nodes, err := b.mesh.List(ctx, p, mesh.ListFilter{IncludeShared: true})
		if err == nil {
			for _, n := range nodes {
				if n.Key.NodeID == targetNodeID {
					return n.Key, true, nil
				}
			}
		}
	}
	return b.ResolveSharedTarget(ctx, p.Owner(), targetNodeID)
}

type schedulerScaleSource struct {
	sched scheduler.Scheduler
	clk   clock.Clock
}

func (s *schedulerScaleSource) Snapshot(ctx context.Context) (autoscale.Snapshot, error) {
	caps, err := s.sched.Snapshot(ctx)
	if err != nil {
		return autoscale.Snapshot{}, err
	}
	pods := make([]autoscale.PodSample, 0, len(caps))
	for _, c := range caps {
		pods = append(pods, autoscale.PodSample{Pod: string(c.Pod), Capacity: c.Capacity})
	}
	return autoscale.Snapshot{Pods: pods, TakenAt: s.clk.Now().UTC()}, nil
}

func emitMeshWebhook(ctx context.Context, disp webhook.Dispatcher, node mesh.Node, prev mesh.Presence) {
	if disp == nil || prev == node.Presence {
		return
	}
	var evType controlv1.WebhookEventType
	switch node.Presence {
	case mesh.PresenceOnline:
		evType = controlv1.EventNodeOnline
	case mesh.PresenceOffline, mesh.PresenceSuspended:
		evType = controlv1.EventNodeOffline
	default:
		return
	}
	data, _ := json.Marshal(map[string]string{"presence": string(node.Presence), "kind": string(node.Kind)})
	_ = disp.Emit(ctx, controlv1.WebhookEvent{
		Type:    evType,
		Owner:   controlv1.Owner{TenantID: string(node.Key.Owner.TenantID), UserID: string(node.Key.Owner.UserID)},
		Subject: string(node.Key.NodeID),
		Data:    data,
	})
}

func emitSandboxWebhook(ctx context.Context, disp webhook.Dispatcher, in scheduler.Intent, st supervisorv1.SlotState, pl *scheduler.Placement) {
	if disp == nil {
		return
	}
	meta := map[string]any{"state": string(st), "desired": string(in.Desired)}
	if pl != nil {
		meta["pod"] = string(pl.Pod)
		meta["epoch"] = int64(pl.Epoch)
	}
	data, _ := json.Marshal(meta)
	_ = disp.Emit(ctx, controlv1.WebhookEvent{
		Type:    controlv1.EventSandboxStateChanged,
		Owner:   controlv1.Owner{TenantID: string(in.Owner.TenantID), UserID: string(in.Owner.UserID)},
		Subject: string(in.SandboxID),
		Data:    data,
	})
}

type runnerComponent struct {
	name   string
	run    func(context.Context) error
	cancel context.CancelFunc
	done   chan struct{}
}

func (r *runnerComponent) Name() string { return r.name }
func (r *runnerComponent) Start(ctx context.Context) error {
	rctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.done = make(chan struct{})
	go func() {
		defer close(r.done)
		_ = r.run(rctx)
	}()
	return nil
}
func (r *runnerComponent) Stop(ctx context.Context) error {
	if r.cancel != nil {
		r.cancel()
	}
	if r.done != nil {
		select {
		case <-r.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

type httpComponent struct {
	server *http.Server
	logger *slog.Logger
}

type redisPresenceAdapter struct {
	mgr *lease.RedisManager
}

func (a *redisPresenceAdapter) key(k ids.NodeKey) string {
	return string(k.Owner.TenantID) + "/" + string(k.Owner.UserID) + "/" + string(k.NodeID)
}

func (a *redisPresenceAdapter) Touch(ctx context.Context, key ids.NodeKey, boot ids.BootID, ttl time.Duration) error {
	return a.mgr.TouchPresence(ctx, a.key(key), string(boot), ttl)
}

func (a *redisPresenceAdapter) Set(ctx context.Context, key ids.NodeKey, p mesh.Presence) error {
	return a.mgr.SetPresence(ctx, a.key(key), string(p))
}

func (a *redisPresenceAdapter) Get(ctx context.Context, key ids.NodeKey) (mesh.Presence, ids.BootID, error) {
	p, b, err := a.mgr.GetPresence(ctx, a.key(key))
	return mesh.Presence(p), ids.BootID(b), err
}

func (h *httpComponent) Name() string { return "http-server" }
func (h *httpComponent) Start(_ context.Context) error {
	go func() {
		if err := h.server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			h.logger.Error("http server error", "err", err)
		}
	}()
	return nil
}
func (h *httpComponent) Stop(ctx context.Context) error {
	return h.server.Shutdown(ctx)
}
