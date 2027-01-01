// Command harness-control is the unified v2 control plane:
//   - 6-table PostgreSQL 16 schema (GORM + embedded goose/v3 migrations; pure-Go SQLite for dev/tests)
//   - go-redis/v9 distributed leases, locks, pairing codes, and live node presence
//   - Gin + validator/v10 clean 7-group REST API + gorilla/websocket signaling hub
//   - Extensible Policy Center with source priority (admin > external > owner) & Ed25519 signed tickets
//   - Fixed-container multi-isolated DSH instance scheduling via harness-supervisor + Click-to-Wake WakeHook
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/api"
	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/config"
	dshext "github.com/harness-sandbox/harness-sandbox/internal/control/extensions/dsh"
	ctli18n "github.com/harness-sandbox/harness-sandbox/internal/control/i18n"
	"github.com/harness-sandbox/harness-sandbox/internal/control/ice"
	"github.com/harness-sandbox/harness-sandbox/internal/control/instance"
	"github.com/harness-sandbox/harness-sandbox/internal/control/lease"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/policy"
	ctlsignal "github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/lifecycle"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(logger); err != nil {
		logger.Error("harness-control exited with error", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	clk := clock.Real()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// 1. Database (PostgreSQL 16 primary / SQLite dev) + embedded goose/v3 migrations.
	db, err := store.Open(ctx, store.DBConfig{
		Driver: cfg.DB.Driver,
		DSN:    cfg.DB.DSN,
	})
	if err != nil {
		return fmt.Errorf("init db: %w", err)
	}
	defer db.Close()
	logger.Info("database ready & goose migrations applied", "driver", db.Driver)

	// 2. Lease, Presence & Pairing stores (go-redis/v9 when REDIS_URL is set, else in-memory).
	memPresence := lease.NewMemoryPresence(clk)
	var (
		leaseStore    lease.Store         = lease.NewMemoryStore(clk)
		presenceStore lease.PresenceStore = memPresence
		pairingStore  lease.PairingStore  = memPresence
		redisMgr      *lease.RedisManager
	)
	if strings.TrimSpace(cfg.Redis.URL) != "" {
		redisMgr, err = lease.NewRedisManager(lease.RedisConfig{
			URL:       cfg.Redis.URL,
			Password:  cfg.Redis.Password,
			DB:        cfg.Redis.DB,
			KeyPrefix: cfg.Redis.KeyPrefix,
			Clock:     clk,
		})
		if err != nil {
			return fmt.Errorf("init redis: %w", err)
		}
		pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		pingErr := redisMgr.Ping(pingCtx)
		cancel()
		if pingErr != nil {
			_ = redisMgr.Close()
			return fmt.Errorf("ping redis: %w", pingErr)
		}
		defer redisMgr.Close()
		leaseStore = redisMgr
		presenceStore = redisMgr
		pairingStore = redisMgr
		logger.Info("enabled go-redis/v9 distributed lease, presence & pairing store")
	}

	// 3. Auth & Users service (bcrypt + golang-jwt/jwt/v5).
	jwtSecret := loadSecretBytes(cfg.Auth.JWTSecretFile, cfg.Auth.JWTSecret)
	authSvc, err := auth.NewService(auth.Config{
		DB:        db.GORM,
		JWTSecret: jwtSecret,
		TokenTTL:  cfg.Auth.TokenTTL,
		Pairing:   pairingStore,
		Clock:     clk,
	})
	if err != nil {
		return fmt.Errorf("init auth: %w", err)
	}
	if cfg.Auth.APIKeysFile != "" {
		if err := authSvc.LoadAPIKeysFile(ctx, cfg.Auth.APIKeysFile); err != nil {
			return fmt.Errorf("load api keys file: %w", err)
		}
	}

	// 4. Relay & ICE service (reads dynamically from relay_endpoints).
	relayKey := loadSecretBytes(cfg.Auth.RelayCipherKeyFile, cfg.Auth.RelayCipherKey)
	cipher, err := store.NewAuthConfigCipher(relayKey)
	if err != nil {
		return fmt.Errorf("init relay cipher: %w", err)
	}
	iceSvc, err := ice.NewService(db.GORM, cipher, cfg.Relays.CredentialTTL, clk)
	if err != nil {
		return fmt.Errorf("init ice: %w", err)
	}
	turnSecret := string(loadSecretBytes(cfg.Relays.TURNSecretFile, ""))
	if err := iceSvc.SeedFromEnv(ctx, cfg.Relays.TURNURLs, turnSecret, cfg.Relays.RelayMultiaddrs); err != nil {
		return fmt.Errorf("seed relays: %w", err)
	}

	// 5. Pure domain-agnostic Policy Engine + Capability Registry + Ed25519 Ticket Signer + i18n Catalog.
	ticketSigner, err := policy.NewTicketSigner(nil, nil, clk)
	if err != nil {
		return fmt.Errorf("init policy ticket signer: %w", err)
	}
	policyEngine := policy.NewEngine(db.GORM, policy.NewRegistry(), ticketSigner, clk)
	i18nCatalog := ctli18n.NewCatalog()

	// 6. gorilla/websocket Signaling Hub.
	wsURL := strings.Replace(cfg.PublicBaseURL, "https://", "wss://", 1)
	wsURL = strings.Replace(wsURL, "http://", "ws://", 1)
	wsURL = strings.TrimRight(wsURL, "/") + "/v1/signal/ws"
	sigHub, err := ctlsignal.NewHub(wsURL, jwtSecret, clk)
	if err != nil {
		return fmt.Errorf("init signal hub: %w", err)
	}

	// 7. Core capability modules: Mesh & Compute Instances register their own policy catalogs & DomainHandlers.
	meshSvc := mesh.NewService(db.GORM, presenceStore, policyEngine, sigHub, clk)
	if err := meshSvc.RegisterPolicy(policyEngine); err != nil {
		return fmt.Errorf("register mesh policy module: %w", err)
	}
	if err := instance.RegisterPolicy(policyEngine); err != nil {
		return fmt.Errorf("register compute policy module: %w", err)
	}

	// 8. Generic Hosts + ProviderRegistry + pluggable extensions (e.g., DSH extension).
	hosts := instance.NewHostRegistry(clk)
	supToken := string(loadSecretBytes(cfg.Supervisor.BearerTokenFile, ""))
	providerRegistry := instance.NewProviderRegistry()

	if cfg.EnableDSHExtension {
		if err := dshext.Register(dshext.Options{
			Policy:          policyEngine,
			Providers:       providerRegistry,
			Hosts:           hosts,
			I18n:            i18nCatalog,
			SupervisorToken: supToken,
		}); err != nil {
			return fmt.Errorf("register dsh extension: %w", err)
		}
		logger.Info("enabled DSH extension (dsh policy domain, i18n catalog, sandbox_slot provider)")
	} else {
		logger.Info("DSH extension disabled via HARNESS_ENABLE_DSH_EXTENSION=false")
	}

	instSvc := instance.NewService(instance.Config{
		DB:               db.GORM,
		Leases:           leaseStore,
		Hosts:            hosts,
		ProviderRegistry: providerRegistry,
		Mesh:             meshSvc,
		Policy:           policyEngine,
		Hub:              sigHub,
		PublicBaseURL:    cfg.PublicBaseURL,
		LeaseTTL:         cfg.Supervisor.LeaseTTL,
		WakeHoldTTL:      cfg.WakeHoldTTL,
		WakeRetry:        cfg.WakeRetryAfter,
		Clock:            clk,
	})

	// 9. Gin API Server.
	apiSrv := api.NewServer(api.Deps{
		Auth:            authSvc,
		Mesh:            meshSvc,
		ICE:             iceSvc,
		Policy:          policyEngine,
		Signal:          sigHub,
		Instances:       instSvc,
		Hosts:           hosts,
		I18n:            i18nCatalog,
		SupervisorToken: supToken,
		CompatPrefixes:  cfg.CompatPrefixes,
		Readiness: func(rctx context.Context) error {
			if err := db.Ping(rctx); err != nil {
				return err
			}
			if redisMgr != nil {
				if err := redisMgr.Ping(rctx); err != nil {
					return err
				}
			}
			return nil
		},
	})

	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	grp := lifecycle.NewGroup()
	grp.Add(&httpComponent{server: httpServer, logger: logger})
	logger.Info("starting harness-control v2", "listen", cfg.ListenAddr, "db", db.Driver, "compat", cfg.CompatPrefixes, "dshExtension", cfg.EnableDSHExtension)
	return grp.Run(ctx)
}

func loadSecretBytes(filePath, raw string) []byte {
	if p := strings.TrimSpace(filePath); p != "" {
		if data, err := os.ReadFile(p); err == nil {
			if s := strings.TrimSpace(string(data)); s != "" {
				return []byte(s)
			}
		}
	}
	if s := strings.TrimSpace(raw); s != "" {
		return []byte(s)
	}
	return nil
}

type httpComponent struct {
	server *http.Server
	logger *slog.Logger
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
