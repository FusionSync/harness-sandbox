// Command fusion-supervisor is the per-Pod PID 1 multi-slot executor that runs
// isolated application slots driven by versioned runtime profiles (profiles/v1).
//
// Wiring order:
//
//  1. config.Loader          load env + file configuration
//  2. profilesv1.Registry    load runtime profiles from FUSION_PROFILES_DIR
//  3. probe.Prober           detect isolation level (L0/L1/L1+/L3) and resource tier (R1/R2)
//  4. procs.Reaper           become child subreaper, reap SIGCHLD
//  5. resources.Controller   cgroup v2 delegation or user-space watchdog
//  6. storage / sandbox      profile-driven mount resolution, .fusion-lock.json, outer bwrap argv builder
//  7. slot.Manager           slot state machine, fd3/file secret delivery, health checks, idle judge
//  8. proxy.Proxy            northbound HTTP/WS reverse proxy to slot UDS or TCP ingress
//  9. api.Server             /v1/slots, /v1/capacity, /v1/metrics, /healthz, /readyz
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/FusionSync/fusion-supervisor/internal/pkg/clock"
	"github.com/FusionSync/fusion-supervisor/internal/pkg/lifecycle"
	pkgmetrics "github.com/FusionSync/fusion-supervisor/internal/pkg/metrics"
	"github.com/FusionSync/fusion-supervisor/internal/pkg/secret"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/api"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/config"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/logredact"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/probe"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/procs"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/proxy"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/resources"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/sandbox"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/slot"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/storage"
	profilesv1 "github.com/FusionSync/fusion-supervisor/profiles/v1"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(logger); err != nil {
		logger.Error("fusion-supervisor exited with error", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	// 1. Load configuration.
	cfg, err := config.NewLoader().Load(os.Environ())
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	// 2. Load runtime profiles from FUSION_PROFILES_DIR (or default /opt/fusion/profiles).
	skipMissingProfiles := os.Getenv(config.EnvProfilesDir) == ""
	profReg, err := profilesv1.LoadRegistryFromPaths(cfg.Paths.ProfilesDir, skipMissingProfiles)
	if err != nil {
		return fmt.Errorf("load runtime profiles: %w", err)
	}
	logger.Info("loaded runtime profiles",
		"profilesDir", cfg.Paths.ProfilesDir,
		"defaultProfile", cfg.DefaultProfile,
		"profiles", profReg.Names(),
	)

	// 2. Startup capability probe.
	probeRes, err := probe.NewProber(cfg).Probe(ctx)
	if err != nil {
		return fmt.Errorf("probe capabilities: %w", err)
	}
	logger.Info("startup capability probe complete",
		"isolationLevel", probeRes.Level,
		"resourceTier", probeRes.Tier,
		"allowedModes", probeRes.AllowedModes,
		"netnsAvailable", probeRes.NetnsAvailable,
		"reasons", probeRes.Reasons,
	)

	// 3. Process spawner, subreaper, and killer.
	clk := clock.Real()
	reaper := procs.NewReaper(clk)
	spawner := procs.NewSpawner()
	killer := procs.NewKiller(reaper)

	// 4. Resource controller (R1 cgroup v2 or R2 user-space watchdog).
	resMgr := resources.NewManager(probeRes.Tier, resources.WithClock(clk))

	// 5. Storage resolver, fencing locker, outer bwrap builder, pasta netns.
	resolver, err := storage.NewResolver(cfg.Paths.StorageRoot)
	if err != nil {
		return fmt.Errorf("init storage resolver: %w", err)
	}
	locker := storage.NewDirLocker()
	builder := sandbox.NewBuilder(cfg.Paths)
	netns := sandbox.NewPastaProvider(cfg.Paths.Pasta)

	// 6. Slot manager + metrics registry.
	reg := pkgmetrics.NewRegistry()
	revealer := secret.NewRevealer()
	slotMgr := slot.NewManager(slot.Deps{
		Config:    cfg,
		Profiles:  profReg,
		Probe:     probeRes,
		Storage:   resolver,
		Locker:    locker,
		Builder:   builder,
		Netns:     netns,
		Spawner:   spawner,
		Reaper:    reaper,
		Killer:    killer,
		Resources: resMgr,
		Redactor:  logredact.NewDefault(),
		Secrets:   secret.NewGenerator(),
		Revealer:  revealer,
		Deliverer: slot.NewSecretDeliverer(revealer),
		Clock:     clk,
		Metrics:   reg,
		Logger:    logger,
	})

	// 7. Northbound data-plane HTTP/WS proxy -> slot UDS.
	dataProxy := proxy.New(slotMgr,
		proxy.WithClock(clk),
		proxy.WithMetrics(reg),
		proxy.WithRevealer(revealer),
	)
	slotMgr.SetOnRevoke(dataProxy.CloseAll)
	slotMgr.SetProxyStats(func(sandboxID string) (int, int, time.Time) {
		st := dataProxy.Stats(sandboxID)
		return int(st.InflightHTTP), int(st.LiveWS), st.LastByteAt
	})

	// 8. Northbound API server + authenticator.
	auth, tlsCfg, err := buildAuthAndTLS(cfg)
	if err != nil {
		return err
	}
	apiSrv := api.NewServer(api.Deps{
		Slots:   slotMgr,
		Proxy:   dataProxy,
		Probe:   probeRes,
		Metrics: reg,
		Auth:    auth,
	}, cfg.DefaultMode)

	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           apiSrv.Handler(),
		TLSConfig:         tlsCfg,
		ReadHeaderTimeout: 10 * time.Second,
	}

	group := lifecycle.NewGroup(lifecycle.WithStopTimeout(cfg.Timeouts.StopGrace + 5*time.Second))
	group.Add(&bgComponent{name: "reaper", runFn: reaper.Run})
	group.Add(&bgComponent{name: "resources-watchdog", runFn: resMgr.RunWatchdog})
	group.Add(&bgComponent{name: "slot-background", runFn: slotMgr.RunBackground})
	group.Add(&httpComponent{
		name:    "supervisor-api",
		server:  httpSrv,
		tlsCert: cfg.TLSCertFile,
		tlsKey:  cfg.TLSKeyFile,
		slotMgr: slotMgr,
		logger:  logger,
	})

	return group.Run(ctx)
}

func buildAuthAndTLS(cfg config.Config) (api.Authenticator, *tls.Config, error) {
	var tlsCfg *tls.Config
	if cfg.TLSCertFile != "" || cfg.TLSKeyFile != "" || cfg.APIAuth == config.APIAuthMTLS {
		tlsCfg = &tls.Config{MinVersion: tls.VersionTLS13}
		if cfg.TLSClientCAFile != "" {
			pemBytes, err := os.ReadFile(cfg.TLSClientCAFile)
			if err != nil {
				return nil, nil, fmt.Errorf("read tls client CA %q: %w", cfg.TLSClientCAFile, err)
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pemBytes) {
				return nil, nil, fmt.Errorf("parse tls client CA %q failed", cfg.TLSClientCAFile)
			}
			tlsCfg.ClientCAs = pool
			tlsCfg.ClientAuth = tls.RequireAndVerifyClientCert
		}
	}

	switch cfg.APIAuth {
	case config.APIAuthMTLS:
		return api.MTLSAuthenticator{}, tlsCfg, nil
	case config.APIAuthBearer:
		if cfg.APIKeyFile == "" {
			return nil, nil, errors.New("config: FUSION_SUPERVISOR_API_KEY_FILE is required when apiAuth=bearer")
		}
		auth, err := api.NewBearerAuthenticatorFromFile(cfg.APIKeyFile)
		if err != nil {
			return nil, nil, err
		}
		return auth, tlsCfg, nil
	default:
		return nil, nil, fmt.Errorf("unsupported apiAuth %q", cfg.APIAuth)
	}
}

type bgComponent struct {
	name   string
	runFn  func(context.Context) error
	cancel context.CancelFunc
	done   chan error
}

func (b *bgComponent) Name() string { return b.name }

func (b *bgComponent) Start(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	b.cancel = cancel
	b.done = make(chan error, 1)
	go func() {
		b.done <- b.runFn(runCtx)
	}()
	return nil
}

func (b *bgComponent) Stop(ctx context.Context) error {
	if b.cancel != nil {
		b.cancel()
	}
	if b.done == nil {
		return nil
	}
	select {
	case err := <-b.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

type httpComponent struct {
	name    string
	server  *http.Server
	tlsCert string
	tlsKey  string
	slotMgr *slot.SlotManager
	logger  *slog.Logger
	ln      net.Listener
	errCh   chan error
}

func (h *httpComponent) Name() string { return h.name }

func (h *httpComponent) Start(_ context.Context) error {
	ln, err := net.Listen("tcp", h.server.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", h.server.Addr, err)
	}
	h.ln = ln
	h.errCh = make(chan error, 1)
	h.logger.Info("fusion-supervisor listening", "addr", ln.Addr().String())
	go func() {
		var serveErr error
		if h.tlsCert != "" && h.tlsKey != "" {
			serveErr = h.server.ServeTLS(ln, h.tlsCert, h.tlsKey)
		} else {
			serveErr = h.server.Serve(ln)
		}
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			h.errCh <- serveErr
		}
		close(h.errCh)
	}()
	return nil
}

func (h *httpComponent) Stop(ctx context.Context) error {
	h.slotMgr.SetPodDraining(true)
	// Drain all active slots before shutting down the HTTP listener.
	for _, sl := range h.slotMgr.List() {
		_ = h.slotMgr.Drain(ctx, sl.SandboxID, 5*time.Second)
	}
	return h.server.Shutdown(ctx)
}
