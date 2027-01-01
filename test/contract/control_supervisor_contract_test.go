package contract_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	ctlapi "github.com/harness-sandbox/harness-sandbox/internal/control/api"
	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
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
	pkgmetrics "github.com/harness-sandbox/harness-sandbox/internal/pkg/metrics"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
	supapi "github.com/harness-sandbox/harness-sandbox/internal/supervisor/api"
	supcfg "github.com/harness-sandbox/harness-sandbox/internal/supervisor/config"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/probe"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/procs"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/proxy"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/sandbox"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/slot"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/storage"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/controlv1"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/meshv1"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

const (
	contractSupBearer  = "contract-supervisor-bearer-secret"
	contractTURNSecret = "contract-coturn-shared-secret"
)

type hookableSlotSpawner struct {
	*inProcessSlotSpawner
	mu      sync.Mutex
	onSpawn func(sandboxID string)
}

func newHookableSlotSpawner() *hookableSlotSpawner {
	return &hookableSlotSpawner{inProcessSlotSpawner: newInProcessSlotSpawner()}
}

func (h *hookableSlotSpawner) SetOnSpawn(fn func(sandboxID string)) {
	h.mu.Lock()
	h.onSpawn = fn
	h.mu.Unlock()
}

func (h *hookableSlotSpawner) Spawn(ctx context.Context, spec procs.SpawnSpec) (procs.Group, error) {
	g, err := h.inProcessSlotSpawner.Spawn(ctx, spec)
	if err != nil {
		return g, err
	}
	var sbID string
	for i := 0; i+2 < len(spec.Args); i++ {
		if spec.Args[i] == "--bind" && strings.HasSuffix(spec.Args[i+2], "/.dsh") {
			parts := strings.Split(filepath.ToSlash(spec.Args[i+1]), "/")
			for j := 0; j+1 < len(parts); j++ {
				if parts[j] == "sandboxes" && j+1 < len(parts) {
					sbID = parts[j+1]
					break
				}
			}
			break
		}
	}
	h.mu.Lock()
	fn := h.onSpawn
	h.mu.Unlock()
	if fn != nil && sbID != "" {
		go fn(sbID)
	}
	return g, nil
}

type controlSupervisorRig struct {
	controlSrv *httptest.Server
	sup1Srv    *httptest.Server
	sup2Srv    *httptest.Server
	sup1Client *supervisorv1.HTTPClient
	sup2Client *supervisorv1.HTTPClient
	spawner1   *hookableSlotSpawner
	spawner2   *hookableSlotSpawner
	hosts      *instance.HostRegistry
	adminToken string
	adminID    string
	ctlClient  *controlv1.HTTPClient
}

func newControlSupervisorRig(t *testing.T, slotsPerSup int) *controlSupervisorRig {
	t.Helper()
	tmp, err := os.MkdirTemp("", "hctl-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	sharedStorageRoot := filepath.Join(tmp, "nfs")

	rev := secret.NewRevealer()
	clk := clock.Real()

	startSupervisor := func(name string) (*httptest.Server, *hookableSlotSpawner) {
		cfg := supcfg.Defaults()
		cfg.SlotsMax = slotsPerSup
		cfg.Paths.StorageRoot = sharedStorageRoot
		cfg.Paths.RunDir = filepath.Join(tmp, "run-"+name)
		cfg.Timeouts.StartReady = 3 * time.Second
		cfg.Timeouts.RevokeDeadline = 2 * time.Second

		resolver, err := storage.NewResolver(cfg.Paths.StorageRoot)
		if err != nil {
			t.Fatal(err)
		}
		sp := newHookableSlotSpawner()
		reg := pkgmetrics.NewRegistry()
		probeRes := probe.Result{
			Level:        supervisorv1.IsolationL1,
			Tier:         probe.TierR2,
			AllowedModes: []supervisorv1.Mode{supervisorv1.ModeCloudHost, supervisorv1.ModeAutonomousAgent},
		}
		mgr := slot.NewManager(slot.Deps{
			Config:    cfg,
			Probe:     probeRes,
			Storage:   resolver,
			Locker:    storage.NewDirLocker(),
			Builder:   sandbox.NewBuilder(cfg.Paths),
			Spawner:   sp,
			Killer:    sp,
			Clock:     clk,
			Metrics:   reg,
			Revealer:  rev,
			LogOutput: &bytes.Buffer{},
		})
		px := proxy.New(mgr, proxy.WithMetrics(reg), proxy.WithRevealer(rev))
		mgr.SetOnRevoke(px.CloseAll)

		srv := supapi.NewServer(supapi.Deps{
			Slots:   mgr,
			Proxy:   px,
			Probe:   probeRes,
			Metrics: reg,
			Auth:    supapi.NewBearerAuthenticator(rev.FromBytes([]byte(contractSupBearer))),
		}, supervisorv1.ModeCloudHost)

		ts := httptest.NewServer(srv.Handler())
		t.Cleanup(ts.Close)
		return ts, sp
	}

	sup1Srv, sp1 := startSupervisor("sup-1")
	sup2Srv, sp2 := startSupervisor("sup-2")

	// Build real v2 harness-control stack (GORM + goose/v3 + Gin + gorilla/websocket).
	ctx := context.Background()
	db, err := store.Open(ctx, store.DBConfig{Driver: store.DriverSQLite, DSN: ":memory:", QuietLog: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	memPresence := lease.NewMemoryPresence(clk)
	authSvc, err := auth.NewService(auth.Config{
		DB:        db.GORM,
		JWTSecret: []byte("contract-jwt-secret-32-bytes-key"),
		Pairing:   memPresence,
		Clock:     clk,
	})
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := store.NewAuthConfigCipher([]byte("contract-relay-key"))
	if err != nil {
		t.Fatal(err)
	}
	iceSvc, err := ice.NewService(db.GORM, cipher, time.Hour, clk)
	if err != nil {
		t.Fatal(err)
	}
	if err := iceSvc.SeedFromEnv(ctx,
		[]string{"stun:stun.harness.local:3478", "turn:turn.harness.local:3478?transport=udp"},
		contractTURNSecret,
		[]string{"/dns4/relay.harness.local/tcp/443/wss/p2p/12D3KooWContractRelay"},
	); err != nil {
		t.Fatal(err)
	}

	signer, err := policy.NewTicketSigner(nil, nil, clk)
	if err != nil {
		t.Fatal(err)
	}
	polEngine := policy.NewEngine(db.GORM, policy.NewRegistry(), signer, clk)
	i18nCat := ctli18n.NewCatalog()
	hub, err := ctlsignal.NewHub("/v1/signal/ws", []byte("contract-signal-secret"), clk)
	if err != nil {
		t.Fatal(err)
	}
	meshSvc := mesh.NewService(db.GORM, memPresence, polEngine, hub, clk)
	if err := meshSvc.RegisterPolicy(polEngine); err != nil {
		t.Fatal(err)
	}
	if err := instance.RegisterPolicy(polEngine); err != nil {
		t.Fatal(err)
	}
	hosts := instance.NewHostRegistry(clk)
	provReg := instance.NewProviderRegistry()
	if err := dshext.Register(dshext.Options{
		Policy:          polEngine,
		Providers:       provReg,
		Hosts:           hosts,
		I18n:            i18nCat,
		SupervisorToken: contractSupBearer,
	}); err != nil {
		t.Fatal(err)
	}
	instSvc := instance.NewService(instance.Config{
		DB:               db.GORM,
		Leases:           lease.NewMemoryStore(clk),
		Hosts:            hosts,
		ProviderRegistry: provReg,
		Mesh:             meshSvc,
		Policy:           polEngine,
		Hub:              hub,
		WakeHoldTTL:      15 * time.Second,
		WakeRetry:        1500 * time.Millisecond,
		Clock:            clk,
	})

	apiSrv := ctlapi.NewServer(ctlapi.Deps{
		Auth:            authSvc,
		Mesh:            meshSvc,
		ICE:             iceSvc,
		Policy:          polEngine,
		Signal:          hub,
		Instances:       instSvc,
		Hosts:           hosts,
		I18n:            i18nCat,
		SupervisorToken: contractSupBearer,
		CompatPrefixes:  []string{"/client"},
	})

	controlSrv := httptest.NewServer(apiSrv.Handler())
	t.Cleanup(controlSrv.Close)
	hub.SetPublicWSURL("ws" + strings.TrimPrefix(controlSrv.URL, "http") + "/v1/signal/ws")

	// Initialize admin via POST /v1/auth/setup.
	ctlClient := controlv1.NewHTTPClient(controlSrv.URL)
	setupResp, err := ctlClient.Setup(ctx, "admin", "ContractAdmin123!", "Contract Admin")
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	ctlClient = controlv1.NewHTTPClient(controlSrv.URL, controlv1.WithBearerToken(setupResp.Token))

	// Register both fixed-container supervisors via POST /v1/hosts/register.
	if _, err := ctlClient.RegisterHost(ctx, "sup-1", sup1Srv.URL, store.ProviderSandboxSlot); err != nil {
		t.Fatalf("RegisterHost sup-1: %v", err)
	}
	if _, err := ctlClient.RegisterHost(ctx, "sup-2", sup2Srv.URL, store.ProviderSandboxSlot); err != nil {
		t.Fatalf("RegisterHost sup-2: %v", err)
	}

	return &controlSupervisorRig{
		controlSrv: controlSrv,
		sup1Srv:    sup1Srv,
		sup2Srv:    sup2Srv,
		sup1Client: supervisorv1.NewHTTPClient(sup1Srv.URL, supervisorv1.WithBearerToken(contractSupBearer)),
		sup2Client: supervisorv1.NewHTTPClient(sup2Srv.URL, supervisorv1.WithBearerToken(contractSupBearer)),
		spawner1:   sp1,
		spawner2:   sp2,
		hosts:      hosts,
		adminToken: setupResp.Token,
		adminID:    setupResp.User.ID,
		ctlClient:  ctlClient,
	}
}

// [C3-1] Bin-Packing placement across fixed-container supervisors.
func TestControlSupervisorC3_1_BinPackingFixedContainers(t *testing.T) {
	rig := newControlSupervisorRig(t, 2)
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		inst, err := rig.ctlClient.CreateInstance(ctx, controlv1.CreateInstanceRequest{
			Provider: store.ProviderSandboxSlot,
			StartNow: true,
		})
		if err != nil {
			t.Fatalf("CreateInstance #%d: %v", i, err)
		}
		if !strings.HasPrefix(inst.ProviderRef, "sup-1/") {
			t.Fatalf("expected bin-packing to place instance #%d on sup-1, got %s", i, inst.ProviderRef)
		}
	}

	// 3rd instance spills cleanly to sup-2.
	inst3, err := rig.ctlClient.CreateInstance(ctx, controlv1.CreateInstanceRequest{
		Provider: store.ProviderSandboxSlot,
		StartNow: true,
	})
	if err != nil {
		t.Fatalf("CreateInstance #3: %v", err)
	}
	if !strings.HasPrefix(inst3.ProviderRef, "sup-2/") {
		t.Fatalf("expected 3rd instance to spill to sup-2, got %s", inst3.ProviderRef)
	}
}

// [C3-2] Cross-host drift & monotonic CAS lease_epoch fencing (dual lock with .harness-lock.json).
func TestControlSupervisorC3_2_CrossHostDriftAndLeaseEpochFencing(t *testing.T) {
	rig := newControlSupervisorRig(t, 2)
	ctx := context.Background()

	inst, err := rig.ctlClient.CreateInstance(ctx, controlv1.CreateInstanceRequest{
		Provider: store.ProviderSandboxSlot,
		StartNow: true,
	})
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	if !strings.HasPrefix(inst.ProviderRef, "sup-1/") {
		t.Fatalf("expected placement on sup-1, got %s", inst.ProviderRef)
	}
	firstEpoch := inst.LeaseEpoch

	if _, err := rig.ctlClient.SuspendInstance(ctx, inst.ID); err != nil {
		t.Fatalf("SuspendInstance: %v", err)
	}

	// Mark sup-1 draining so the next wake drifts to sup-2 with strictly higher CAS epoch.
	rig.hosts.SetDraining("sup-1", true)

	woken, err := rig.ctlClient.StartInstance(ctx, inst.ID)
	if err != nil {
		t.Fatalf("StartInstance (drift): %v", err)
	}
	if !strings.HasPrefix(woken.ProviderRef, "sup-2/") || woken.LeaseEpoch <= firstEpoch {
		t.Fatalf("expected drift to sup-2 with epoch > %d, got ref=%s epoch=%d", firstEpoch, woken.ProviderRef, woken.LeaseEpoch)
	}

	// Stale ensure on old supervisor sup-1 with old epoch MUST be fenced by .harness-lock.json!
	_, staleErr := rig.sup1Client.Ensure(ctx, supervisorv1.EnsureRequest{
		SandboxID:  inst.ID,
		Generation: firstEpoch,
		Mode:       supervisorv1.ModeCloudHost,
		Mounts: []supervisorv1.Mount{
			{Kind: supervisorv1.MountDSHHome, Source: "sandboxes/" + inst.ID + "/dsh-home"},
			{Kind: supervisorv1.MountWorkspace, Source: "sandboxes/" + inst.ID + "/workspace"},
		},
		Lease: supervisorv1.Lease{
			Epoch:  firstEpoch,
			Holder: "sup-1",
		},
	})
	if staleErr == nil {
		t.Fatal("expected stale-epoch ensure on old supervisor to be rejected")
	}
	var supAPI *supervisorv1.APIError
	if !errors.As(staleErr, &supAPI) || supAPI.Err.Code != supervisorv1.ErrorCodeStaleEpoch {
		t.Fatalf("expected supervisorv1 stale_epoch error, got %v", staleErr)
	}
}

// [C3-3] Suspended instance Click-to-Wake (<1.5s) via WakeHook + gorilla/websocket + archive on delete.
func TestControlSupervisorC3_3_ClickToWakeAndArchiveOnDelete(t *testing.T) {
	rig := newControlSupervisorRig(t, 2)
	ctx := context.Background()

	v1Mesh := meshv1.NewHTTPClient(rig.controlSrv.URL, meshv1.PrefixV1, meshv1.WithBearerToken(rig.adminToken))
	compatMesh := meshv1.NewHTTPClient(rig.controlSrv.URL, meshv1.PrefixCompat, meshv1.WithBearerToken(rig.adminToken))

	// 1. Create & start an instance once, register its in-slot node carrying instance_id -> auto-backfills instances.node_id!
	inst, err := rig.ctlClient.CreateInstance(ctx, controlv1.CreateInstanceRequest{
		Provider: store.ProviderSandboxSlot,
		StartNow: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	sbPub, sbPriv, _ := ed25519.GenerateKey(rand.Reader)
	sbDN, _, _ := mesh.DeriveDeviceNetID(sbPub)
	registerSlot := func(bootID string) (*websocket.Conn, string) {
		ch, err := compatMesh.Challenge(ctx, meshv1.ChallengeRequest{TerminalID: inst.ID})
		if err != nil {
			t.Errorf("challenge: %v", err)
			return nil, ""
		}
		nonce, _ := base64.StdEncoding.DecodeString(ch.Nonce)
		reg, err := compatMesh.Register(ctx, meshv1.RegisterRequest{
			TerminalID:  inst.ID,
			InstanceID:  inst.ID,
			DeviceNetID: sbDN,
			PublicKey:   base64.StdEncoding.EncodeToString(sbPub),
			Nonce:       ch.Nonce,
			Signature:   base64.StdEncoding.EncodeToString(ed25519.Sign(sbPriv, nonce)),
			BootID:      bootID,
			Kind:        "cloud_sandbox",
		})
		if err != nil {
			t.Errorf("register: %v", err)
			return nil, ""
		}
		ws, _, err := websocket.DefaultDialer.Dial(reg.ControlPlane.WebsocketURL+"?token="+reg.ControlPlane.Token, nil)
		if err != nil {
			t.Errorf("dial ws: %v", err)
			return nil, ""
		}
		if err := compatMesh.Ready(ctx, meshv1.ReadyRequest{TerminalID: inst.ID, BootID: bootID}); err != nil {
			t.Errorf("ready: %v", err)
		}
		return ws, reg.NodeID
	}

	ws1, nodeID := registerSlot("boot-1")
	if ws1 != nil {
		_ = ws1.Close()
	}

	// Verify instances.node_id was automatically backfilled!
	refreshedInst, err := rig.ctlClient.GetInstance(ctx, inst.ID)
	if err != nil || refreshedInst.NodeID == nil || *refreshedInst.NodeID != nodeID {
		t.Fatalf("expected instances.node_id=%s, got %+v err=%v", nodeID, refreshedInst, err)
	}

	// 2. Suspend the instance
	if _, err := rig.ctlClient.SuspendInstance(ctx, inst.ID); err != nil {
		t.Fatal(err)
	}

	// Wire spawner callback to simulate the woken slot registering boot-2 and connecting WS!
	receivedCh := make(chan ctlsignal.Envelope, 2)
	onWakeSpawn := func(sbID string) {
		if sbID != inst.ID {
			return
		}
		ws2, _ := registerSlot("boot-2")
		if ws2 == nil {
			return
		}
		defer ws2.Close()
		_ = ws2.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, raw, err := ws2.ReadMessage()
		if err == nil {
			var env ctlsignal.Envelope
			if json.Unmarshal(raw, &env) == nil {
				receivedCh <- env
			}
		}
	}
	rig.spawner1.SetOnSpawn(onWakeSpawn)
	rig.spawner2.SetOnSpawn(onWakeSpawn)

	// 3. Send signal to suspended instance node -> WakeHook returns 202 Waking and flushes offer with targetBootId="boot-2" in <1.5s!
	start := time.Now()
	sigResp, status, err := v1Mesh.Signal(ctx, meshv1.SignalRequest{
		FromTerminalID: "desktop-1",
		ToTerminalID:   inst.ID,
		Kind:           "offer",
		Payload:        json.RawMessage(`{"sdp":"v=0-wake-offer"}`),
	})
	if err != nil || status != http.StatusAccepted || !sigResp.Waking {
		t.Fatalf("expected 202 waking=true, got status=%d resp=%+v err=%v", status, sigResp, err)
	}

	select {
	case env := <-receivedCh:
		elapsed := time.Since(start)
		if elapsed > 1500*time.Millisecond {
			t.Fatalf("Click-to-Wake took %v (>1500ms)", elapsed)
		}
		if env.TargetBootID != "boot-2" || env.Kind != "offer" {
			t.Fatalf("unexpected flushed envelope: %+v", env)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for woken slot to receive flushed offer")
	}

	// 4. Delete instance -> associated node MUST be archived (NOT hard-deleted)!
	if err := rig.ctlClient.DeleteInstance(ctx, inst.ID); err != nil {
		t.Fatalf("DeleteInstance: %v", err)
	}
	archivedNode, err := rig.ctlClient.GetNode(ctx, nodeID)
	if err != nil {
		t.Fatalf("archived node must still exist: %v", err)
	}
	if archivedNode.Status != store.NodeStatusArchived {
		t.Fatalf("expected archived status, got %q", archivedNode.Status)
	}
}
