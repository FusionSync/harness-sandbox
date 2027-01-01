package contract_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/FusionSync/harness-control/pkg/sdk/controlv1"
	"github.com/FusionSync/harness-control/pkg/sdk/meshv1"
	southboundv1 "github.com/FusionSync/harness-control/pkg/southbound/v1"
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
)

const contractSupBearer = "contract-supervisor-bearer-secret"

type hookableSlotSpawner struct {
	*inProcessSlotSpawner
	mu      sync.Mutex
	onSpawn func(instanceID string)
}

func newHookableSlotSpawner() *hookableSlotSpawner {
	return &hookableSlotSpawner{inProcessSlotSpawner: newInProcessSlotSpawner()}
}

func (h *hookableSlotSpawner) SetOnSpawn(fn func(instanceID string)) {
	h.mu.Lock()
	h.onSpawn = fn
	h.mu.Unlock()
}

func (h *hookableSlotSpawner) Spawn(ctx context.Context, spec procs.SpawnSpec) (procs.Group, error) {
	g, err := h.inProcessSlotSpawner.Spawn(ctx, spec)
	if err != nil {
		return g, err
	}
	var instID string
	for i := 0; i+2 < len(spec.Args); i++ {
		if spec.Args[i] == "--bind" && strings.HasSuffix(spec.Args[i+2], "/.dsh") {
			parts := strings.Split(filepath.ToSlash(spec.Args[i+1]), "/")
			for j := 0; j+1 < len(parts); j++ {
				if (parts[j] == "instances" || parts[j] == "sandboxes") && j+1 < len(parts) {
					instID = parts[j+1]
					break
				}
			}
			break
		}
	}
	h.mu.Lock()
	fn := h.onSpawn
	h.mu.Unlock()
	if fn != nil && instID != "" {
		go fn(instID)
	}
	return g, nil
}

type controlSupervisorRig struct {
	controlURL string
	sup1Srv    *httptest.Server
	sup2Srv    *httptest.Server
	sup1Client *southboundv1.HTTPClient
	sup2Client *southboundv1.HTTPClient
	spawner1   *hookableSlotSpawner
	spawner2   *hookableSlotSpawner
	adminToken string
	ctlClient  *controlv1.HTTPClient
}

func freeTCPAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func resolveHarnessControlBin(t *testing.T) string {
	t.Helper()
	if p := strings.TrimSpace(os.Getenv("HARNESS_CONTROL_BIN")); p != "" {
		return p
	}
	sibling := filepath.Clean(filepath.Join(repoRoot(t), "..", "harness-control"))
	if _, err := os.Stat(filepath.Join(sibling, "cmd", "harness-control", "main.go")); err != nil {
		t.Skip("sibling ../harness-control not present and HARNESS_CONTROL_BIN unset")
	}
	bin := filepath.Join(t.TempDir(), "harness-control")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/harness-control")
	cmd.Dir = sibling
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build harness-control: %v\n%s", err, string(out))
	}
	return bin
}

func newControlSupervisorRig(t *testing.T, slotsPerSup int) *controlSupervisorRig {
	t.Helper()
	controlBin := resolveHarnessControlBin(t)

	tmp, err := os.MkdirTemp("", "hs-sb-*")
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
			Level:        southboundv1.IsolationL1,
			Tier:         probe.TierR2,
			AllowedModes: []southboundv1.Mode{southboundv1.ModeCloudHost, southboundv1.ModeAutonomousAgent},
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
		}, southboundv1.ModeCloudHost)

		ts := httptest.NewServer(srv.Handler())
		t.Cleanup(ts.Close)
		return ts, sp
	}

	sup1Srv, sp1 := startSupervisor("sup-1")
	sup2Srv, sp2 := startSupervisor("sup-2")

	// Spawn real harness-control binary with HARNESS_MODULE_COMPUTE=true.
	addr := freeTCPAddr(t)
	controlURL := "http://" + addr
	cmd := exec.Command(controlBin)
	var ctlLogs bytes.Buffer
	cmd.Stdout = &ctlLogs
	cmd.Stderr = &ctlLogs
	cmd.Env = append(os.Environ(),
		"HARNESS_CONTROL_LISTEN_ADDR="+addr,
		"HARNESS_CONTROL_PUBLIC_BASE_URL="+controlURL,
		"HARNESS_CONTROL_DB_DRIVER=sqlite",
		"HARNESS_CONTROL_DB_DSN="+filepath.Join(tmp, "control.db"),
		"HARNESS_MODULE_COMPUTE=true",
		"HARNESS_COMPUTE_SUPERVISOR_TOKEN="+contractSupBearer,
		"HARNESS_CONTROL_COMPAT_PREFIXES=/client",
	)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start harness-control: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	})

	deadline := time.Now().Add(8 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		resp, err := http.Get(controlURL + "/readyz")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("harness-control failed to become ready:\n%s", ctlLogs.String())
	}

	ctx := context.Background()
	ctlClient := controlv1.NewHTTPClient(controlURL)
	setupResp, err := ctlClient.Setup(ctx, "admin", "ContractAdmin123!", "Contract Admin")
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	ctlClient = controlv1.NewHTTPClient(controlURL, controlv1.WithBearerToken(setupResp.Token))

	if _, err := ctlClient.RegisterHost(ctx, "sup-1", sup1Srv.URL, "supervisor_slot"); err != nil {
		t.Fatalf("RegisterHost sup-1: %v", err)
	}
	if _, err := ctlClient.RegisterHost(ctx, "sup-2", sup2Srv.URL, "supervisor_slot"); err != nil {
		t.Fatalf("RegisterHost sup-2: %v", err)
	}

	return &controlSupervisorRig{
		controlURL: controlURL,
		sup1Srv:    sup1Srv,
		sup2Srv:    sup2Srv,
		sup1Client: southboundv1.NewHTTPClient(sup1Srv.URL, southboundv1.WithBearerToken(contractSupBearer)),
		sup2Client: southboundv1.NewHTTPClient(sup2Srv.URL, southboundv1.WithBearerToken(contractSupBearer)),
		spawner1:   sp1,
		spawner2:   sp2,
		adminToken: setupResp.Token,
		ctlClient:  ctlClient,
	}
}

// [C3-1] Bin-Packing placement across harness-supervisor hosts over pkg/southbound/v1.
func TestControlSupervisorC3_1_BinPackingFixedContainers(t *testing.T) {
	rig := newControlSupervisorRig(t, 2)
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		inst, err := rig.ctlClient.CreateInstance(ctx, controlv1.CreateInstanceRequest{
			Provider: "supervisor_slot",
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
		Provider: "supervisor_slot",
		StartNow: true,
	})
	if err != nil {
		t.Fatalf("CreateInstance #3: %v", err)
	}
	if !strings.HasPrefix(inst3.ProviderRef, "sup-2/") {
		t.Fatalf("expected 3rd instance to spill to sup-2, got %s", inst3.ProviderRef)
	}
}

// [C3-2] Suspended instance Click-to-Wake (<1.5s) via harness-control WakeHook + archive on delete.
func TestControlSupervisorC3_2_ClickToWakeAndArchiveOnDelete(t *testing.T) {
	rig := newControlSupervisorRig(t, 2)
	ctx := context.Background()

	v1Mesh := meshv1.NewHTTPClient(rig.controlURL, meshv1.PrefixV1, meshv1.WithBearerToken(rig.adminToken))
	compatMesh := meshv1.NewHTTPClient(rig.controlURL, meshv1.PrefixCompat, meshv1.WithBearerToken(rig.adminToken))

	inst, err := rig.ctlClient.CreateInstance(ctx, controlv1.CreateInstanceRequest{
		Provider: "supervisor_slot",
		StartNow: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	firstEpoch := inst.LeaseEpoch

	sbPub, sbPriv, _ := ed25519.GenerateKey(rand.Reader)
	sum := sha256.Sum256(sbPub)
	sbDN := "dn_" + hex.EncodeToString(sum[:])[:32]
	registerSlot := func(bootID string) (*websocket.Conn, string) {
		ch, err := compatMesh.Challenge(ctx, meshv1.ChallengeRequest{TerminalID: inst.ID})
		if err != nil {
			t.Errorf("challenge: %v", err)
			return nil, ""
		}
		nonce, _ := base64.StdEncoding.DecodeString(ch.Nonce)
		reg, err := compatMesh.Register(ctx, meshv1.RegisterRequest{
			TerminalID:  inst.ID,
			DeviceNetID: sbDN,
			PublicKey:   base64.StdEncoding.EncodeToString(sbPub),
			Nonce:       ch.Nonce,
			Signature:   base64.StdEncoding.EncodeToString(ed25519.Sign(sbPriv, nonce)),
			BootID:      bootID,
			Kind:        "cloud_host",
			Extra:       map[string]any{"instance_id": inst.ID},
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

	refreshedInst, err := rig.ctlClient.GetInstance(ctx, inst.ID)
	if err != nil || refreshedInst.NodeID == nil || *refreshedInst.NodeID != nodeID {
		t.Fatalf("expected instances.node_id=%s, got %+v err=%v", nodeID, refreshedInst, err)
	}

	if _, err := rig.ctlClient.SuspendInstance(ctx, inst.ID); err != nil {
		t.Fatal(err)
	}

	type sigEnv struct {
		Kind         string `json:"kind"`
		TargetBootID string `json:"targetBootId"`
	}
	receivedCh := make(chan sigEnv, 2)
	onWakeSpawn := func(instID string) {
		if instID != inst.ID {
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
			var env sigEnv
			if json.Unmarshal(raw, &env) == nil {
				receivedCh <- env
			}
		}
	}
	rig.spawner1.SetOnSpawn(onWakeSpawn)
	rig.spawner2.SetOnSpawn(onWakeSpawn)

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
		if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
			t.Fatalf("Click-to-Wake took %v (>1500ms)", elapsed)
		}
		if env.TargetBootID != "boot-2" || env.Kind != "offer" {
			t.Fatalf("unexpected flushed envelope: %+v", env)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for woken slot to receive flushed offer")
	}

	// Stale-epoch ensure on peer supervisor sup-2 sharing storage must be fenced by .harness-lock.json!
	_, staleErr := rig.sup2Client.Ensure(ctx, southboundv1.EnsureRequest{
		InstanceID: inst.ID,
		Generation: firstEpoch,
		Mode:       southboundv1.ModeCloudHost,
		Mounts: []southboundv1.Mount{
			{Kind: southboundv1.MountAppHome, Source: fmt.Sprintf("instances/%s/app-home", inst.ID)},
			{Kind: southboundv1.MountWorkspace, Source: fmt.Sprintf("instances/%s/workspace", inst.ID)},
		},
		Lease: southboundv1.Lease{Epoch: firstEpoch, Holder: "sup-2"},
	})
	var apiErr *southboundv1.APIError
	if !errors.As(staleErr, &apiErr) || apiErr.Err.Code != southboundv1.ErrorCodeStaleEpoch {
		t.Fatalf("expected southboundv1 stale_epoch error, got %v", staleErr)
	}

	// Delete instance -> linked node MUST be archived (never hard-deleted).
	if err := rig.ctlClient.DeleteInstance(ctx, inst.ID); err != nil {
		t.Fatalf("DeleteInstance: %v", err)
	}
	archivedNode, err := rig.ctlClient.GetNode(ctx, nodeID)
	if err != nil || archivedNode.Status != "archived" {
		t.Fatalf("expected archived node, got %+v err=%v", archivedNode, err)
	}
}
