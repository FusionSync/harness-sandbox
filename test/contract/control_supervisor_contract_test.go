package contract_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	ctlapi "github.com/harness-sandbox/harness-sandbox/internal/control/api"
	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/autoscale"
	"github.com/harness-sandbox/harness-sandbox/internal/control/compat"
	"github.com/harness-sandbox/harness-sandbox/internal/control/grant"
	"github.com/harness-sandbox/harness-sandbox/internal/control/ice"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/persist/memory"
	"github.com/harness-sandbox/harness-sandbox/internal/control/scheduler"
	ctlsignal "github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/control/wake"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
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
	contractSvcAPIKey  = "contract-control-service-key"
	contractTURNSecret = "contract-coturn-shared-secret"
)

type contractGrantSignalBridge struct {
	grants *grant.DefaultService
}

func (b *contractGrantSignalBridge) CanSignal(ctx context.Context, caller ids.Owner, target ids.NodeKey) (bool, error) {
	dec, err := b.grants.CheckAccess(ctx, caller, target)
	if err != nil {
		return false, err
	}
	return dec.Allowed, nil
}

func (b *contractGrantSignalBridge) ResolveSharedTarget(ctx context.Context, caller ids.Owner, targetNodeID ids.NodeID) (ids.NodeKey, bool, error) {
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
	// Extract sandboxID from --bind <storage>/sandboxes/<id>/dsh-home /home/sandbox/.dsh.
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
	authProv   *auth.BuiltinProvider
	store      *memory.Store
	meshReg    *mesh.DefaultRegistry
	supPool    *scheduler.SupervisorPool
	sched      *scheduler.DefaultScheduler
	hub        *ctlsignal.EmbeddedWSHub
	wakeCoord  *wake.DefaultCoordinator
	cancelBg   context.CancelFunc
}

func newControlSupervisorRig(t *testing.T, slotsPerSup int) *controlSupervisorRig {
	t.Helper()
	// Use a short temp dir so Unix domain socket paths stay well below Linux's 108-byte sun_path limit.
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

	// Build real harness-control stack.
	authProv, err := auth.NewBuiltinProvider(auth.WithClock(clk), auth.WithRevealer(rev))
	if err != nil {
		t.Fatal(err)
	}
	authProv.AddAPIKey(rev.FromBytes([]byte(contractSvcAPIKey)), auth.Principal{
		TenantID: "t1",
		UserID:   "svc-control",
		Subject:  "svc-control",
		Roles:    []string{auth.RoleService, auth.RoleAdmin},
	})

	store, err := memory.NewStore(memory.WithClock(clk))
	if err != nil {
		t.Fatal(err)
	}
	grantSigner, err := grant.NewEd25519Signer(nil, nil, clk)
	if err != nil {
		t.Fatal(err)
	}
	grantSvc := grant.NewService(store.GrantRepositoryAdapter(), grantSigner, clk)

	iceIssuer := ice.NewIssuer(ice.IssuerConfig{
		TURNURLs: []string{
			"stun:stun.harness.local:3478",
			"turn:turn.harness.local:3478?transport=udp",
		},
		Relays: []ice.RelayService{
			{ID: "relay-1", Multiaddrs: []string{"/dns4/relay.harness.local/tcp/443/wss/p2p/12D3KooWContractRelay"}},
		},
		SecretSource: ice.NewStaticSecretSource(rev.FromBytes([]byte(contractTURNSecret)), "k1"),
		Revealer:     rev,
		Clock:        clk,
		DefaultTTL:   time.Hour,
	})

	meshReg := mesh.NewRegistry(
		store,
		store.PresenceStoreAdapter(),
		store,
		mesh.WithClock(clk),
		mesh.WithSharedNodeLister(grantSvc),
	)

	hub, err := ctlsignal.NewEmbeddedWSHub(ctlsignal.WSHubConfig{Revealer: rev, Clock: clk})
	if err != nil {
		t.Fatal(err)
	}
	sigRouter := ctlsignal.NewRouter(
		meshReg,
		hub,
		ctlsignal.WithClock(clk),
		ctlsignal.WithAccessChecker(&contractGrantSignalBridge{grants: grantSvc}),
	)

	supPool := scheduler.NewSupervisorPool(clk)
	supBearerSec := rev.FromBytes([]byte(contractSupBearer))
	factory := scheduler.NewHTTPClientFactory(nil, supBearerSec, rev)
	sharedBackend := scheduler.NewSharedPoolBackend(scheduler.BackendSharedPool, supPool, factory, scheduler.NewBinPacker(), clk)
	agentBackend := scheduler.NewSharedPoolBackend(scheduler.BackendAgentSandbox, supPool, factory, scheduler.NewBinPacker(), clk)

	sched := scheduler.NewScheduler(scheduler.Deps{
		Repo:   store,
		Leases: store.LeaseStoreAdapter(),
		Backends: map[scheduler.BackendKind]scheduler.RuntimeBackend{
			scheduler.BackendSharedPool:   sharedBackend,
			scheduler.BackendAgentSandbox: agentBackend,
		},
		Mesh:     meshReg,
		Clock:    clk,
		LeaseTTL: 30 * time.Second,
	})

	wakeCoord := wake.NewCoordinator(wake.Config{
		Pending:       store,
		Mesh:          meshReg,
		Scheduler:     sched,
		Router:        sigRouter,
		Clock:         clk,
		HoldTTL:       30 * time.Second,
		RetryAfter:    1500 * time.Millisecond,
		SweepInterval: 100 * time.Millisecond,
	})
	sigRouter.SetInterceptor(wakeCoord)

	reg := pkgmetrics.NewRegistry()
	apiSrv := ctlapi.NewServer(ctlapi.Deps{
		Auth:      authProv,
		Mesh:      meshReg,
		ICE:       iceIssuer,
		Grants:    grantSvc,
		Signal:    sigRouter,
		Hub:       hub,
		Scheduler: sched,
		Scaler:    autoscale.NewCalculator(),
		Watermark: autoscale.Watermark{
			MinWarmSlots:      1,
			TargetUtilization: 0.75,
			SlotsPerPod:       slotsPerSup,
		},
		Metrics: reg,
	},
		ctlapi.WithWakeHelper(wakeCoord),
		ctlapi.WithSupervisorPool(supPool),
		ctlapi.WithSupervisorBearer(supBearerSec, rev),
		ctlapi.WithPairing(authProv),
	)
	sched.SetOnRevoke(func(id ids.SandboxID) {
		apiSrv.CloseProxyConnections(id)
	})

	topMux := http.NewServeMux()
	topMux.Handle("/", apiSrv.Handler())
	if err := compat.NewMounter(nil).Mount(topMux, apiSrv.MeshHandler(), compat.Options{
		Prefixes: []string{compat.DefaultPrefix},
	}); err != nil {
		t.Fatal(err)
	}

	controlSrv := httptest.NewServer(topMux)
	t.Cleanup(controlSrv.Close)

	wsBase := "ws" + strings.TrimPrefix(controlSrv.URL, "http") + "/v1/signal/ws"
	hub.SetPublicWSURL(wsBase)

	bgCtx, cancelBg := context.WithCancel(context.Background())
	t.Cleanup(cancelBg)
	go func() { _ = wakeCoord.Run(bgCtx) }()

	// Register both real supervisors via HTTP /v1/supervisors/register.
	registerSup := func(pod, baseURL string) {
		body, _ := json.Marshal(map[string]string{
			"pod":     pod,
			"baseUrl": baseURL,
			"backend": string(scheduler.BackendSharedPool),
		})
		req, _ := http.NewRequest(http.MethodPost, controlSrv.URL+"/v1/supervisors/register", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+contractSvcAPIKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("register supervisor %s failed: resp=%v err=%v", pod, resp, err)
		}
		resp.Body.Close()
	}
	registerSup("sup-1", sup1Srv.URL)
	registerSup("sup-2", sup2Srv.URL)

	return &controlSupervisorRig{
		controlSrv: controlSrv,
		sup1Srv:    sup1Srv,
		sup2Srv:    sup2Srv,
		sup1Client: supervisorv1.NewHTTPClient(sup1Srv.URL, supervisorv1.WithBearerToken(contractSupBearer)),
		sup2Client: supervisorv1.NewHTTPClient(sup2Srv.URL, supervisorv1.WithBearerToken(contractSupBearer)),
		spawner1:   sp1,
		spawner2:   sp2,
		authProv:   authProv,
		store:      store,
		meshReg:    meshReg,
		supPool:    supPool,
		sched:      sched,
		hub:        hub,
		wakeCoord:  wakeCoord,
		cancelBg:   cancelBg,
	}
}

// [C3-1] Bin-Packing placement & pod-deletion-cost verification.
func TestControlSupervisorC3_1_BinPackingAndDeletionCost(t *testing.T) {
	rig := newControlSupervisorRig(t, 2)
	ctx := context.Background()
	ctlClient := controlv1.NewHTTPClient(rig.controlSrv.URL, controlv1.WithBearerToken(contractSvcAPIKey))

	for _, id := range []string{"sb-pack-1", "sb-pack-2"} {
		if _, err := ctlClient.UpsertIntent(ctx, controlv1.SandboxIntent{
			SandboxID: id,
			Owner:     controlv1.Owner{TenantID: "t1", UserID: "u1"},
			Mode:      supervisorv1.ModeCloudHost,
			Desired:   controlv1.DesiredActive,
			Pool:      controlv1.PoolShared,
		}); err != nil {
			t.Fatalf("UpsertIntent %s: %v", id, err)
		}
		view, err := ctlClient.Ensure(ctx, id)
		if err != nil {
			t.Fatalf("Ensure %s: %v", id, err)
		}
		if view.Pod != "sup-1" {
			t.Fatalf("expected bin-packing to place %s on sup-1, got %s", id, view.Pod)
		}
	}

	// Verify autoscale summary & deletion costs: sup-1 = 200, sup-2 = 0 (tail pod empty).
	resp, err := http.Get(rig.controlSrv.URL + "/v1/autoscale/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var summary autoscale.PoolSummary
	if err := json.NewDecoder(resp.Body).Decode(&summary); err != nil {
		t.Fatal(err)
	}
	if summary.TotalSlots != 4 || summary.UsedSlots != 2 || summary.FreeWarmSlots != 2 {
		t.Fatalf("unexpected pool summary: %+v", summary)
	}
	if summary.DeletionCosts["sup-1"] != 200 {
		t.Fatalf("expected sup-1 deletion cost 200, got %d", summary.DeletionCosts["sup-1"])
	}
	if summary.DeletionCosts["sup-2"] != 0 {
		t.Fatalf("expected empty tail pod sup-2 deletion cost 0, got %d", summary.DeletionCosts["sup-2"])
	}

	// 3rd sandbox spills cleanly to sup-2.
	if _, err := ctlClient.UpsertIntent(ctx, controlv1.SandboxIntent{
		SandboxID: "sb-pack-3",
		Owner:     controlv1.Owner{TenantID: "t1", UserID: "u1"},
		Mode:      supervisorv1.ModeCloudHost,
		Desired:   controlv1.DesiredActive,
		Pool:      controlv1.PoolShared,
	}); err != nil {
		t.Fatal(err)
	}
	view3, err := ctlClient.Ensure(ctx, "sb-pack-3")
	if err != nil {
		t.Fatalf("Ensure sb-pack-3: %v", err)
	}
	if view3.Pod != "sup-2" {
		t.Fatalf("expected 3rd sandbox to spill to sup-2, got %s", view3.Pod)
	}
}

// [C3-2] Cross-node drift & monotonic single-writer lease epoch fencing (dual lock).
func TestControlSupervisorC3_2_CrossNodeDriftAndLeaseEpochFencing(t *testing.T) {
	rig := newControlSupervisorRig(t, 2)
	ctx := context.Background()
	ctlClient := controlv1.NewHTTPClient(rig.controlSrv.URL, controlv1.WithBearerToken(contractSvcAPIKey))

	if _, err := ctlClient.UpsertIntent(ctx, controlv1.SandboxIntent{
		SandboxID: "sb-drift-1",
		Owner:     controlv1.Owner{TenantID: "t1", UserID: "u1"},
		Mode:      supervisorv1.ModeCloudHost,
		Desired:   controlv1.DesiredActive,
		Pool:      controlv1.PoolShared,
	}); err != nil {
		t.Fatal(err)
	}

	v1, err := ctlClient.Ensure(ctx, "sb-drift-1")
	if err != nil {
		t.Fatalf("Ensure #1: %v", err)
	}
	if v1.Pod != "sup-1" || v1.LeaseEpoch != 1 {
		t.Fatalf("expected placement on sup-1 epoch 1, got pod=%s epoch=%d", v1.Pod, v1.LeaseEpoch)
	}

	// Suspend on sup-1.
	if err := ctlClient.Suspend(ctx, "sb-drift-1"); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	// Mark sup-1 draining so the next wake drifts to sup-2 with strictly higher epoch.
	rig.supPool.SetDraining("sup-1", true)

	v2, err := ctlClient.Ensure(ctx, "sb-drift-1")
	if err != nil {
		t.Fatalf("Ensure #2 (drift): %v", err)
	}
	if v2.Pod != "sup-2" || v2.LeaseEpoch <= v1.LeaseEpoch {
		t.Fatalf("expected drift to sup-2 with epoch > %d, got pod=%s epoch=%d", v1.LeaseEpoch, v2.Pod, v2.LeaseEpoch)
	}

	// Stale write/ensure on old supervisor sup-1 with old epoch MUST be fenced by .harness-lock.json!
	_, staleErr := rig.sup1Client.Ensure(ctx, supervisorv1.EnsureRequest{
		SandboxID:  "sb-drift-1",
		Generation: 1,
		Mode:       supervisorv1.ModeCloudHost,
		Mounts: []supervisorv1.Mount{
			{Kind: supervisorv1.MountDSHHome, Source: "sandboxes/sb-drift-1/dsh-home"},
			{Kind: supervisorv1.MountWorkspace, Source: "sandboxes/sb-drift-1/workspace"},
		},
		Lease: supervisorv1.Lease{
			Epoch:  v1.LeaseEpoch, // stale epoch 1 < active epoch 2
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

// [C3-3] Full DeviceNet mesh flow + compat wire protocol + built-in WS signaling +
// coturn TURN HMAC-SHA1 verification + cross-user grant & immediate revocation.
func TestControlSupervisorC3_3_MeshCompatWSTurnAndGrants(t *testing.T) {
	rig := newControlSupervisorRig(t, 2)
	ctx := context.Background()

	aliceTok, err := rig.authProv.Issue(ctx, auth.Principal{
		TenantID: "t1", UserID: "alice", Subject: "alice", Roles: []string{auth.RoleUser},
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	bobTok, err := rig.authProv.Issue(ctx, auth.Principal{
		TenantID: "t1", UserID: "bob", Subject: "bob", Roles: []string{auth.RoleUser},
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	aliceMesh := meshv1.NewHTTPClient(rig.controlSrv.URL, meshv1.PrefixCompat, meshv1.WithBearerToken(aliceTok))
	bobMesh := meshv1.NewHTTPClient(rig.controlSrv.URL, meshv1.PrefixCompat, meshv1.WithBearerToken(bobTok))

	// 1. Alice boots terminal via /client/terminal/report/register.
	repReg, err := aliceMesh.ReportRegister(ctx, meshv1.ReportRegisterRequest{
		BootID:   "alice-boot-1",
		Hostname: "alice-laptop",
	})
	if err != nil {
		t.Fatalf("ReportRegister: %v", err)
	}
	if repReg.TerminalID == "" || repReg.HeartbeatIntervalSeconds != 60 {
		t.Fatalf("unexpected ReportRegisterResponse: %+v", repReg)
	}
	aliceTermID := repReg.TerminalID

	// 2. Heartbeat matches current boot_id; stale boot_id returns 409 Conflict.
	if _, err := aliceMesh.ReportHeartbeat(ctx, meshv1.ReportHeartbeatRequest{
		TerminalID: aliceTermID,
		BootID:     "alice-boot-1",
	}); err != nil {
		t.Fatalf("ReportHeartbeat: %v", err)
	}
	if _, err := aliceMesh.ReportHeartbeat(ctx, meshv1.ReportHeartbeatRequest{
		TerminalID: aliceTermID,
		BootID:     "stale-boot",
	}); err == nil {
		t.Fatal("expected 409 Conflict for stale boot_id")
	} else if apiErr, ok := err.(*meshv1.APIError); !ok || apiErr.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 APIError, got %v", err)
	}

	// 3. Alice completes DeviceNet challenge + Ed25519 signature proof + register.
	alicePub, alicePriv, _ := ed25519.GenerateKey(rand.Reader)
	aliceDN, err := mesh.DeriveDeviceNetID(alicePub)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := aliceMesh.Challenge(ctx, meshv1.ChallengeRequest{
		TerminalID:  aliceTermID,
		DeviceNetID: string(aliceDN),
		PublicKey:   base64.StdEncoding.EncodeToString(alicePub),
	})
	if err != nil {
		t.Fatalf("Challenge: %v", err)
	}
	nonceBytes, err := base64.StdEncoding.DecodeString(ch.Nonce)
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(alicePriv, nonceBytes)
	regResp, err := aliceMesh.Register(ctx, meshv1.RegisterRequest{
		TerminalID:  aliceTermID,
		DeviceNetID: string(aliceDN),
		PublicKey:   base64.StdEncoding.EncodeToString(alicePub),
		Nonce:       ch.Nonce,
		Signature:   base64.StdEncoding.EncodeToString(sig),
		BootID:      "alice-boot-1",
		Kind:        "desktop",
		DisplayName: "Alice MacBook",
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if regResp.ControlPlane.Token == "" || regResp.ControlPlane.WebsocketURL == "" {
		t.Fatalf("missing control_plane WS credentials: %+v", regResp.ControlPlane)
	}

	// Verify TURN HMAC-SHA1 credential matches coturn `use-auth-secret`.
	iceResp, err := aliceMesh.ICEServers(ctx, aliceTermID)
	if err != nil {
		t.Fatalf("ICEServers: %v", err)
	}
	var turnChecked bool
	for _, sv := range iceResp.ICEServers {
		if sv.Username != "" {
			if !ice.VerifyTURNCredential([]byte(contractTURNSecret), sv.Username, sv.Credential, time.Now().UTC()) {
				t.Fatalf("coturn TURN HMAC-SHA1 credential failed verification: %+v", sv)
			}
			turnChecked = true
		}
	}
	if !turnChecked {
		t.Fatal("expected at least one TURN server with credentials")
	}

	// 4. Alice connects to built-in RFC 6455 WebSocket signaling channel.
	aliceWS, aliceBR := dialSignalWS(t, regResp.ControlPlane.WebsocketURL, regResp.ControlPlane.Token)
	defer aliceWS.Close()

	// 5. Bob registers his desktop node.
	bobPub, bobPriv, _ := ed25519.GenerateKey(rand.Reader)
	bobDN, err := mesh.DeriveDeviceNetID(bobPub)
	if err != nil {
		t.Fatal(err)
	}
	bobCh, err := bobMesh.Challenge(ctx, meshv1.ChallengeRequest{TerminalID: "bob-desk"})
	if err != nil {
		t.Fatal(err)
	}
	bobNonce, _ := base64.StdEncoding.DecodeString(bobCh.Nonce)
	if _, err := bobMesh.Register(ctx, meshv1.RegisterRequest{
		TerminalID:  "bob-desk",
		DeviceNetID: string(bobDN),
		PublicKey:   base64.StdEncoding.EncodeToString(bobPub),
		Nonce:       bobCh.Nonce,
		Signature:   base64.StdEncoding.EncodeToString(ed25519.Sign(bobPriv, bobNonce)),
		BootID:      "bob-boot-1",
		Kind:        "desktop",
	}); err != nil {
		t.Fatalf("Bob Register: %v", err)
	}

	// Before grant, Bob cannot signal Alice's desktop.
	if _, status, err := bobMesh.Signal(ctx, meshv1.SignalRequest{
		FromTerminalID: "bob-desk",
		ToTerminalID:   aliceTermID,
		Kind:           "offer",
		Payload:        json.RawMessage(`{"sdp":"before-grant"}`),
	}); err == nil || (status != http.StatusNotFound && status != http.StatusForbidden) {
		t.Fatalf("expected unauthorized signal before grant, got status=%d err=%v", status, err)
	}

	// 6. Alice creates a cross-user grant for Bob.
	grantReqBody, _ := json.Marshal(map[string]any{
		"nodeId":        aliceTermID,
		"granteeUserId": "bob",
		"role":          "guest",
		"scopes":        []string{"allowedRoots:/workspace/shared", "sessions:s-42", "allowTerminal:false"},
	})
	gReq, _ := http.NewRequest(http.MethodPost, rig.controlSrv.URL+"/v1/grants", bytes.NewReader(grantReqBody))
	gReq.Header.Set("Authorization", "Bearer "+aliceTok)
	gReq.Header.Set("Content-Type", "application/json")
	gResp, err := http.DefaultClient.Do(gReq)
	if err != nil || gResp.StatusCode != http.StatusCreated {
		t.Fatalf("create grant failed: resp=%v err=%v", gResp, err)
	}
	var createdGrant grant.Grant
	_ = json.NewDecoder(gResp.Body).Decode(&createdGrant)
	gResp.Body.Close()

	// Bob now sees Alice's desktop in /client/devicenet/devices.
	bobDevs, err := bobMesh.Devices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundAlice := false
	for _, d := range bobDevs.Devices {
		if d.TerminalID == aliceTermID {
			foundAlice = true
		}
	}
	if !foundAlice {
		t.Fatalf("expected Bob's device list to include granted device %s: %+v", aliceTermID, bobDevs.Devices)
	}

	// Bob sends signal to Alice -> Alice receives it in real time over WS!
	sigResp, status, err := bobMesh.Signal(ctx, meshv1.SignalRequest{
		FromTerminalID: "bob-desk",
		ToTerminalID:   aliceTermID,
		Kind:           "offer",
		Payload:        json.RawMessage(`{"sdp":"v=0-bob-offer"}`),
	})
	if err != nil || status != http.StatusOK || !sigResp.OK {
		t.Fatalf("Bob signal with grant failed: status=%d resp=%+v err=%v", status, sigResp, err)
	}
	env := readSignalEnvelope(t, aliceWS, aliceBR, 2*time.Second)
	if env.Kind != "offer" || string(env.Payload) != `{"sdp":"v=0-bob-offer"}` {
		t.Fatalf("Alice received unexpected WS signal envelope: %+v", env)
	}

	// 7. Alice revokes Bob's grant -> immediate denial!
	delReq, _ := http.NewRequest(http.MethodDelete, rig.controlSrv.URL+"/v1/grants/"+createdGrant.ID, nil)
	delReq.Header.Set("Authorization", "Bearer "+aliceTok)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusOK {
		t.Fatalf("revoke grant failed: resp=%v err=%v", delResp, err)
	}
	delResp.Body.Close()

	if _, status, err := bobMesh.Signal(ctx, meshv1.SignalRequest{
		FromTerminalID: "bob-desk",
		ToTerminalID:   aliceTermID,
		Kind:           "offer",
		Payload:        json.RawMessage(`{"sdp":"after-revoke"}`),
	}); err == nil || (status != http.StatusNotFound && status != http.StatusForbidden) {
		t.Fatalf("expected immediate denial after grant revoke, got status=%d err=%v", status, err)
	}
}

// [C3-4] Suspended cloud_sandbox signal interception Click-to-Wake (<1.5s) end-to-end.
func TestControlSupervisorC3_4_ClickToWakeSignalingUnder1500ms(t *testing.T) {
	rig := newControlSupervisorRig(t, 2)
	ctx := context.Background()

	aliceTok, err := rig.authProv.Issue(ctx, auth.Principal{
		TenantID: "t1", UserID: "alice", Subject: "alice", Roles: []string{auth.RoleUser},
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ctlClient := controlv1.NewHTTPClient(rig.controlSrv.URL, controlv1.WithBearerToken(contractSvcAPIKey))
	compatMesh := meshv1.NewHTTPClient(rig.controlSrv.URL, meshv1.PrefixCompat, meshv1.WithBearerToken(aliceTok))
	v1Mesh := meshv1.NewHTTPClient(rig.controlSrv.URL, meshv1.PrefixV1, meshv1.WithBearerToken(aliceTok))

	// Create cloud_sandbox intent and ensure once, register with boot-1, then suspend.
	if _, err := ctlClient.UpsertIntent(ctx, controlv1.SandboxIntent{
		SandboxID: "sb-wake-1",
		Owner:     controlv1.Owner{TenantID: "t1", UserID: "alice"},
		Mode:      supervisorv1.ModeCloudHost,
		Desired:   controlv1.DesiredActive,
		Pool:      controlv1.PoolShared,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctlClient.Ensure(ctx, "sb-wake-1"); err != nil {
		t.Fatal(err)
	}

	sbPub, sbPriv, _ := ed25519.GenerateKey(rand.Reader)
	sbDN, err := mesh.DeriveDeviceNetID(sbPub)
	if err != nil {
		t.Fatal(err)
	}
	registerSandbox := func(bootID string) (net.Conn, *bufio.Reader) {
		ch, err := compatMesh.Challenge(ctx, meshv1.ChallengeRequest{TerminalID: "sb-wake-1"})
		if err != nil {
			t.Errorf("sandbox challenge: %v", err)
			return nil, nil
		}
		nonce, _ := base64.StdEncoding.DecodeString(ch.Nonce)
		reg, err := compatMesh.Register(ctx, meshv1.RegisterRequest{
			TerminalID:  "sb-wake-1",
			DeviceNetID: string(sbDN),
			PublicKey:   base64.StdEncoding.EncodeToString(sbPub),
			Nonce:       ch.Nonce,
			Signature:   base64.StdEncoding.EncodeToString(ed25519.Sign(sbPriv, nonce)),
			BootID:      bootID,
			Kind:        "cloud_sandbox",
		})
		if err != nil {
			t.Errorf("sandbox register: %v", err)
			return nil, nil
		}
		ws, br := dialSignalWS(t, reg.ControlPlane.WebsocketURL, reg.ControlPlane.Token)
		if err := compatMesh.Ready(ctx, meshv1.ReadyRequest{TerminalID: "sb-wake-1", BootID: bootID}); err != nil {
			t.Errorf("sandbox ready: %v", err)
		}
		return ws, br
	}

	oldWS, _ := registerSandbox("sb-boot-1")
	if oldWS != nil {
		oldWS.Close()
	}

	// Suspend sb-wake-1 and confirm it STILL appears in /client/devicenet/devices as suspended.
	if err := ctlClient.Suspend(ctx, "sb-wake-1"); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	devs, err := compatMesh.Devices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var foundSuspended bool
	for _, d := range devs.Devices {
		if d.TerminalID == "sb-wake-1" && d.Presence == "suspended" && !d.Online {
			foundSuspended = true
		}
	}
	if !foundSuspended {
		t.Fatalf("expected sb-wake-1 visible with presence=suspended, got %+v", devs.Devices)
	}

	// Wire spawner callback: when supervisor starts the woken sb-wake-1 slot,
	// simulate the in-slot harness-devicenet registering boot-2, connecting WS, and sending Ready.
	receivedCh := make(chan ctlsignal.Envelope, 4)
	wsDone := make(chan struct{})
	onWakeSpawn := func(sbID string) {
		if sbID != "sb-wake-1" {
			return
		}
		ws, br := registerSandbox("sb-boot-2")
		if ws == nil {
			return
		}
		defer ws.Close()
		defer close(wsDone)
		for {
			env, err := tryReadSignalEnvelope(ws, br, 500*time.Millisecond)
			if err != nil {
				return
			}
			receivedCh <- env
			if len(receivedCh) >= 2 {
				return
			}
		}
	}
	rig.spawner1.SetOnSpawn(onWakeSpawn)
	rig.spawner2.SetOnSpawn(onWakeSpawn)

	// Measure Click-to-Wake end-to-end latency (< 1.5s)!
	wakeStart := time.Now()

	// Signal #1 via /client (compat): must return HTTP 200 plain {ok:true}.
	compatResp, compatStatus, err := compatMesh.Signal(ctx, meshv1.SignalRequest{
		FromTerminalID: "alice-desktop",
		ToTerminalID:   "sb-wake-1",
		Kind:           "offer",
		Payload:        json.RawMessage(`{"sdp":"wake-offer-compat"}`),
	})
	if err != nil || compatStatus != http.StatusOK || !compatResp.OK || compatResp.Waking {
		t.Fatalf("compat wake signal expected 200 {ok:true}, got status=%d resp=%+v err=%v", compatStatus, compatResp, err)
	}

	// Signal #2 via /v1/mesh while waking: returns HTTP 202 {ok:true, waking:true, retry_after_ms:1500}
	// (or 200 if wake already finished instantaneously!).
	v1Resp, v1Status, err := v1Mesh.Signal(ctx, meshv1.SignalRequest{
		FromTerminalID: "alice-desktop",
		ToTerminalID:   "sb-wake-1",
		Kind:           "candidate",
		Payload:        json.RawMessage(`{"cand":"wake-cand-v1"}`),
	})
	if err != nil || !v1Resp.OK || (v1Status != http.StatusAccepted && v1Status != http.StatusOK) {
		t.Fatalf("v1 wake signal unexpected: status=%d resp=%+v err=%v", v1Status, v1Resp, err)
	}

	// Verify the woken sandbox receives the held signal rebound to new boot_id in < 1.5s!
	select {
	case env := <-receivedCh:
		elapsed := time.Since(wakeStart)
		if elapsed >= 1500*time.Millisecond {
			t.Fatalf("Click-to-Wake took %v (>= 1.5s SLA)", elapsed)
		}
		if env.TargetBootID != "sb-boot-2" {
			t.Fatalf("expected flushed signal rebound to sb-boot-2, got %q", env.TargetBootID)
		}
		if env.Kind != "offer" || string(env.Payload) != `{"sdp":"wake-offer-compat"}` {
			t.Fatalf("unexpected flushed envelope: %+v", env)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Click-to-Wake flushed signal on woken sandbox WS")
	}
	<-wsDone
}

// [C3-5] Autonomous agent data-plane transparent proxy (auto-wake from suspended +
// HTTP SSE stream + bidirectional WS Upgrade + <2s force Revoke closing WS with 1008).
func TestControlSupervisorC3_5_DataPlaneProxyAutoWakeAndRevokeUnder2s(t *testing.T) {
	rig := newControlSupervisorRig(t, 2)
	ctx := context.Background()

	agentOwnerTok, err := rig.authProv.Issue(ctx, auth.Principal{
		TenantID: "t1", UserID: "agent-user", Subject: "agent-user", Roles: []string{auth.RoleUser},
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ctlClient := controlv1.NewHTTPClient(rig.controlSrv.URL, controlv1.WithBearerToken(agentOwnerTok))

	// Create autonomous_agent sandbox intent — do NOT call Ensure yet (starts suspended).
	if _, err := ctlClient.UpsertIntent(ctx, controlv1.SandboxIntent{
		SandboxID: "sb-agent-1",
		Owner:     controlv1.Owner{TenantID: "t1", UserID: "agent-user"},
		Mode:      supervisorv1.ModeAutonomousAgent,
		Desired:   controlv1.DesiredActive,
		Pool:      controlv1.PoolShared,
	}); err != nil {
		t.Fatalf("UpsertIntent: %v", err)
	}

	// 1. First HTTP SSE stream request hits suspended sandbox -> auto-wakes & streams!
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ctlClient.TunnelBase("sb-agent-1")+"/api/stream", nil)
	req.Header.Set("Authorization", "Bearer "+agentOwnerTok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("proxy stream (auto-wake): %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "chunk-3") {
		t.Fatalf("unexpected auto-woke proxy stream: status=%d body=%q", resp.StatusCode, body)
	}

	// 2. Open bidirectional WebSocket through harness-control -> harness-supervisor -> slot UDS.
	wsConn, err := net.DialTimeout("tcp", strings.TrimPrefix(rig.controlSrv.URL, "http://"), 2*time.Second)
	if err != nil {
		t.Fatalf("dial proxy ws: %v", err)
	}
	defer wsConn.Close()
	_, err = fmt.Fprintf(wsConn,
		"GET /v1/sandboxes/sb-agent-1/proxy/ws HTTP/1.1\r\n"+
			"Host: localhost\r\n"+
			"Authorization: Bearer %s\r\n"+
			"Upgrade: websocket\r\n"+
			"Connection: Upgrade\r\n"+
			"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n"+
			"Sec-WebSocket-Version: 13\r\n\r\n", agentOwnerTok)
	if err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(wsConn)
	line, err := br.ReadString('\n')
	if err != nil || !strings.Contains(line, "101") {
		t.Fatalf("expected 101 Switching Protocols over control proxy, got %q err=%v", line, err)
	}
	for {
		h, err := br.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if h == "\r\n" {
			break
		}
	}

	// Bidirectional echo across control -> supervisor -> slot UDS.
	const msg = "AGENT_PROXY_WS_OK"
	if _, err := wsConn.Write([]byte(msg)); err != nil {
		t.Fatal(err)
	}
	echoBuf := make([]byte, len(msg))
	if _, err := io.ReadFull(br, echoBuf); err != nil || string(echoBuf) != msg {
		t.Fatalf("ws echo mismatch: got %q err=%v", echoBuf, err)
	}

	// 3. Force Revoke must complete in < 2s AND sever WS with close code 1008!
	revStart := time.Now()
	if err := ctlClient.Revoke(ctx, "sb-agent-1"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if elapsed := time.Since(revStart); elapsed >= 2*time.Second {
		t.Fatalf("Revoke took %v (>= 2s)", elapsed)
	}

	_ = wsConn.SetReadDeadline(time.Now().Add(time.Second))
	closeFrame := make([]byte, 4)
	if _, err := io.ReadFull(br, closeFrame); err != nil {
		t.Fatalf("expected WS 1008 close frame on revoke, got err=%v", err)
	}
	if closeFrame[0] != 0x88 || closeFrame[1] != 0x02 || closeFrame[2] != 0x03 || closeFrame[3] != 0xF0 {
		t.Fatalf("expected WS 1008 close frame (880203f0), got %x", closeFrame)
	}

	// 4. Subsequent proxy request after revoke must be rejected.
	reqAfter, _ := http.NewRequestWithContext(ctx, http.MethodGet, ctlClient.TunnelBase("sb-agent-1")+"/api/stream", nil)
	reqAfter.Header.Set("Authorization", "Bearer "+agentOwnerTok)
	respAfter, err := http.DefaultClient.Do(reqAfter)
	if err != nil {
		t.Fatal(err)
	}
	respAfter.Body.Close()
	if respAfter.StatusCode != http.StatusGone {
		t.Fatalf("expected 410 Gone after revoke, got %d", respAfter.StatusCode)
	}
}

func dialSignalWS(t *testing.T, wsURL, token string) (net.Conn, *bufio.Reader) {
	t.Helper()
	hostPort := strings.TrimPrefix(wsURL, "ws://")
	path := "/v1/signal/ws"
	if idx := strings.IndexByte(hostPort, '/'); idx > 0 {
		path = hostPort[idx:]
		hostPort = hostPort[:idx]
	}
	conn, err := net.DialTimeout("tcp", hostPort, 2*time.Second)
	if err != nil {
		t.Fatalf("dial signal ws %s: %v", hostPort, err)
	}
	_, err = fmt.Fprintf(conn,
		"GET %s?token=%s HTTP/1.1\r\n"+
			"Host: %s\r\n"+
			"Upgrade: websocket\r\n"+
			"Connection: Upgrade\r\n"+
			"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n"+
			"Sec-WebSocket-Version: 13\r\n\r\n", path, token, hostPort)
	if err != nil {
		conn.Close()
		t.Fatalf("write ws handshake: %v", err)
	}
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "101") {
		conn.Close()
		t.Fatalf("signal ws handshake failed: %q err=%v", statusLine, err)
	}
	for {
		h, err := br.ReadString('\n')
		if err != nil {
			conn.Close()
			t.Fatalf("read ws headers: %v", err)
		}
		if h == "\r\n" {
			break
		}
	}
	return conn, br
}

func readSignalEnvelope(t *testing.T, conn net.Conn, br *bufio.Reader, timeout time.Duration) ctlsignal.Envelope {
	t.Helper()
	env, err := tryReadSignalEnvelope(conn, br, timeout)
	if err != nil {
		t.Fatalf("readSignalEnvelope: %v", err)
	}
	return env
}

func tryReadSignalEnvelope(conn net.Conn, br *bufio.Reader, timeout time.Duration) (ctlsignal.Envelope, error) {
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	var hdr [2]byte
	if _, err := io.ReadFull(br, hdr[:]); err != nil {
		return ctlsignal.Envelope{}, err
	}
	length := uint64(hdr[1] & 0x7F)
	switch length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(br, ext[:]); err != nil {
			return ctlsignal.Envelope{}, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(br, ext[:]); err != nil {
			return ctlsignal.Envelope{}, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(br, payload); err != nil {
		return ctlsignal.Envelope{}, err
	}
	var env ctlsignal.Envelope
	if err := json.Unmarshal(payload, &env); err != nil {
		return ctlsignal.Envelope{}, fmt.Errorf("unmarshal %q: %w", string(payload), err)
	}
	return env, nil
}
