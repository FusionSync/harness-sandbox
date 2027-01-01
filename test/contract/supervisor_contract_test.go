package contract_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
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
	"syscall"
	"testing"
	"time"

	southboundv1 "github.com/FusionSync/fusion-control/pkg/southbound/v1"
	"github.com/FusionSync/fusion-supervisor/internal/pkg/clock"
	pkgmetrics "github.com/FusionSync/fusion-supervisor/internal/pkg/metrics"
	"github.com/FusionSync/fusion-supervisor/internal/pkg/secret"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/api"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/config"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/probe"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/procs"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/proxy"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/sandbox"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/slot"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/storage"
	profilesv1 "github.com/FusionSync/fusion-supervisor/profiles/v1"
)

func testContractProfileRegistry(t *testing.T) *profilesv1.Registry {
	t.Helper()
	reg, err := profilesv1.NewRegistry(profilesv1.Profile{
		APIVersion: profilesv1.APIVersionV1,
		Kind:       profilesv1.KindRuntimeProfile,
		Metadata:   profilesv1.Metadata{Name: "contract-uds"},
		Command:    []string{"/opt/fusion/node/bin/node", "/opt/app/server.mjs"},
		Mounts: profilesv1.MountMapping{
			AppHome:   "/home/sandbox/.app",
			Workspace: "/home/sandbox/workspace",
			Cache:     "/home/sandbox/.cache",
			Shared:    "/home/sandbox/shared",
		},
		Ingress: profilesv1.IngressSpec{
			Type:             profilesv1.IngressUnix,
			Socket:           "/run/fusion/slot/gatekeeper.sock",
			Auth:             profilesv1.IngressAuthBearer,
			InjectRoleHeader: true,
		},
		Control: &profilesv1.ControlSpec{
			Enabled:          true,
			RuntimeStatePath: "/internal/control/runtime-state",
			DrainPath:        "/internal/control/drain",
			ActionPathPrefix: "/internal/control/",
			Auth:             profilesv1.HealthAuthSupervisor,
		},
		HealthCheck: profilesv1.HealthCheckSpec{
			Type:                    profilesv1.HealthCheckHTTP,
			Path:                    "/internal/control/runtime-state",
			ExpectedStatus:          200,
			Auth:                    profilesv1.HealthAuthSupervisor,
			ReadinessTimeoutSeconds: 3,
		},
		Secrets: profilesv1.SecretDeliverySpec{
			Fd3: &profilesv1.Fd3Spec{
				Enabled:       true,
				Version:       1,
				IncludeSocket: true,
				Fields: []profilesv1.Fd3Field{
					{Key: "gatekeeperToken", Secret: profilesv1.SecretIngressToken},
					{Key: "supervisorToken", Secret: profilesv1.SecretSupervisorToken},
					{Key: "internalToken", Secret: profilesv1.SecretInternalToken},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

// inProcessSlotSpawner simulates spawning a slot by starting a real Unix domain
// socket HTTP+WS server at the slot's private HostSlotRunDir/gatekeeper.sock
// using the exact secrets delivered over fd 3.
type inProcessSlotSpawner struct {
	mu      sync.Mutex
	nextPID int
	servers map[int]*http.Server
	sockets map[int]string
}

func newInProcessSlotSpawner() *inProcessSlotSpawner {
	return &inProcessSlotSpawner{
		servers: make(map[int]*http.Server),
		sockets: make(map[int]string),
	}
}

func (s *inProcessSlotSpawner) Spawn(_ context.Context, spec procs.SpawnSpec) (procs.Group, error) {
	// Extract host slot run dir from bwrap --bind <hostRunDir> /run/fusion/slot.
	var hostRunDir string
	for i := 0; i+2 < len(spec.Args); i++ {
		if spec.Args[i] == "--bind" && spec.Args[i+2] == sandbox.SandboxSlotRun {
			hostRunDir = spec.Args[i+1]
			break
		}
	}
	if hostRunDir == "" {
		return procs.Group{}, errors.New("contract test: hostSlotRunDir not found in bwrap args")
	}

	dupFD, err := syscall.Dup(int(spec.ExtraFiles[0].Fd()))
	if err != nil {
		return procs.Group{}, err
	}
	fd3File := os.NewFile(uintptr(dupFD), "fd3")

	s.mu.Lock()
	s.nextPID++
	pid := 50000 + s.nextPID
	s.mu.Unlock()

	go func() {
		defer fd3File.Close()
		raw, err := io.ReadAll(fd3File)
		if err != nil {
			return
		}
		var payload slot.Fd3Payload
		if err := json.Unmarshal(raw, &payload); err != nil {
			return
		}

		sockPath := filepath.Join(hostRunDir, "gatekeeper.sock")
		_ = os.Remove(sockPath)
		ln, err := net.Listen("unix", sockPath)
		if err != nil {
			return
		}

		mux := http.NewServeMux()
		var draining bool
		var mu sync.Mutex

		mux.HandleFunc("/internal/control/runtime-state", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+payload.SupervisorToken {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			mu.Lock()
			d := draining
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(southboundv1.RuntimeSnapshot{
				ActiveTurns:     0,
				ActiveTerminals: 0,
				Draining:        d,
			})
		})
		mux.HandleFunc("/internal/control/drain", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+payload.SupervisorToken {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			mu.Lock()
			draining = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true}`))
		})
		mux.HandleFunc("/internal/control/auth", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+payload.SupervisorToken {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"injected":true}`))
		})
		mux.HandleFunc("/internal/control/bootstrap", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+payload.SupervisorToken {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"bootstrapped":true,"echo":%s}`, string(body))
		})
		mux.HandleFunc("/api/stream", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+payload.GatekeeperToken {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			for i := 1; i <= 3; i++ {
				fmt.Fprintf(w, "data: chunk-%d\n\n", i)
				if fl != nil {
					fl.Flush()
				}
			}
		})
		mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+payload.GatekeeperToken {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			key := r.Header.Get("Sec-WebSocket-Key")
			sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
			accept := base64.StdEncoding.EncodeToString(sum[:])

			hj := w.(http.Hijacker)
			conn, rw, err := hj.Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + accept + "\r\n\r\n")
			_ = rw.Flush()
			_, _ = io.Copy(conn, rw)
		})

		srv := &http.Server{Handler: mux}
		s.mu.Lock()
		s.servers[pid] = srv
		s.sockets[pid] = sockPath
		s.mu.Unlock()
		_ = srv.Serve(ln)
	}()

	return procs.Group{PID: pid, PGID: pid}, nil
}

func (s *inProcessSlotSpawner) Terminate(_ context.Context, g procs.Group, _ time.Duration) error {
	return s.Kill(g)
}

func (s *inProcessSlotSpawner) Kill(g procs.Group) error {
	s.mu.Lock()
	srv := s.servers[g.PID]
	sock := s.sockets[g.PID]
	delete(s.servers, g.PID)
	delete(s.sockets, g.PID)
	s.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
	if sock != "" {
		_ = os.Remove(sock)
	}
	return nil
}

func (s *inProcessSlotSpawner) WaitEmpty(_ context.Context, _ procs.Group) error { return nil }

func TestSupervisorV1ContractRoundTrip(t *testing.T) {
	tmp, err := os.MkdirTemp("/tmp", "hsup-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	cfg := config.Defaults()
	cfg.SlotsMax = 4
	cfg.Paths.StorageRoot = filepath.Join(tmp, "storage")
	cfg.Paths.RunDir = filepath.Join(tmp, "run")
	cfg.Timeouts.StartReady = 3 * time.Second
	cfg.Timeouts.RevokeDeadline = 2 * time.Second

	resolver, err := storage.NewResolver(cfg.Paths.StorageRoot)
	if err != nil {
		t.Fatal(err)
	}
	spawner := newInProcessSlotSpawner()
	reg := pkgmetrics.NewRegistry()
	rev := secret.NewRevealer()
	probeRes := probe.Result{
		Level:        southboundv1.IsolationL1,
		Tier:         probe.TierR2,
		AllowedModes: []southboundv1.Mode{southboundv1.ModeCloudHost, southboundv1.ModeAutonomousAgent},
	}

	slotMgr := slot.NewManager(slot.Deps{
		Config:    cfg,
		Profiles:  testContractProfileRegistry(t),
		Probe:     probeRes,
		Storage:   resolver,
		Locker:    storage.NewDirLocker(),
		Builder:   sandbox.NewBuilder(cfg.Paths),
		Spawner:   spawner,
		Killer:    spawner,
		Clock:     clock.Real(),
		Metrics:   reg,
		Revealer:  rev,
		LogOutput: &bytes.Buffer{},
	})
	dataProxy := proxy.New(slotMgr, proxy.WithMetrics(reg), proxy.WithRevealer(rev))
	slotMgr.SetOnRevoke(dataProxy.CloseAll)

	const apiKey = "contract-test-bearer-secret-key"
	srv := api.NewServer(api.Deps{
		Slots:   slotMgr,
		Proxy:   dataProxy,
		Probe:   probeRes,
		Metrics: reg,
		Auth:    api.NewBearerAuthenticator(rev.FromBytes([]byte(apiKey))),
	}, southboundv1.ModeCloudHost)

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Unauthenticated client rejected with 401.
	unauthClient := southboundv1.NewHTTPClient(ts.URL)
	if _, err := unauthClient.Capacity(context.Background()); err == nil {
		t.Fatal("expected unauthenticated error")
	}

	client := southboundv1.NewHTTPClient(ts.URL, southboundv1.WithBearerToken(apiKey))
	ctx := context.Background()

	// 1. Ensure sandbox.
	ens, err := client.Ensure(ctx, southboundv1.EnsureRequest{
		InstanceID: "sb-contract-1",
		Generation: 1,
		Mode:       southboundv1.ModeCloudHost,
		Lease:      southboundv1.Lease{Epoch: 5, Holder: "pod-contract"},
		Auth:       &southboundv1.AuthInjection{ControlPlaneURL: "https://cp.local", AccessToken: "access-123"},
	})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if ens.State != southboundv1.SlotReady || ens.IsolationLevel != southboundv1.IsolationL1 {
		t.Fatalf("unexpected EnsureResponse: %+v", ens)
	}

	// 2. Get status & Capacity.
	st, err := client.Get(ctx, "sb-contract-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if st.State != southboundv1.SlotReady || st.LeaseEpoch != 5 {
		t.Fatalf("unexpected status: %+v", st)
	}
	capResp, err := client.Capacity(ctx)
	if err != nil {
		t.Fatalf("Capacity: %v", err)
	}
	if capResp.SlotsTotal != 4 || capResp.SlotsUsed != 1 || capResp.SlotsWarm != 3 {
		t.Fatalf("unexpected capacity: %+v", capResp)
	}

	// 3. Control bootstrap forwarding.
	ctrlOut, err := client.Control(ctx, "sb-contract-1", southboundv1.ControlBootstrap, json.RawMessage(`{"sessionId":"s1"}`))
	if err != nil {
		t.Fatalf("Control bootstrap: %v", err)
	}
	if !strings.Contains(string(ctrlOut), `"bootstrapped":true`) {
		t.Fatalf("unexpected control response: %s", ctrlOut)
	}

	// 4. HTTP streaming over data-plane proxy.
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, client.ProxyBase("sb-contract-1")+"/api/stream", nil)
	req.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("proxy stream: %v", err)
	}
	streamBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(streamBody), "chunk-3") {
		t.Fatalf("unexpected stream response: status=%d body=%q", resp.StatusCode, streamBody)
	}

	// 5. WebSocket Upgrade + bidirectional echo + < 2s force Revoke closes WS with code 1008.
	wsConn, err := net.DialTimeout("tcp", strings.TrimPrefix(ts.URL, "http://"), 2*time.Second)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer wsConn.Close()
	_, err = fmt.Fprintf(wsConn,
		"GET /v1/slots/sb-contract-1/proxy/ws HTTP/1.1\r\n"+
			"Host: localhost\r\n"+
			"Authorization: Bearer %s\r\n"+
			"Upgrade: websocket\r\n"+
			"Connection: Upgrade\r\n"+
			"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n"+
			"Sec-WebSocket-Version: 13\r\n\r\n", apiKey)
	if err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(wsConn)
	line, err := br.ReadString('\n')
	if err != nil || !strings.Contains(line, "101") {
		t.Fatalf("expected 101, got %q err=%v", line, err)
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

	// Verify bidirectional frame exchange.
	if _, err := wsConn.Write([]byte("CONTRACT_WS_OK")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len("CONTRACT_WS_OK"))
	if _, err := io.ReadFull(br, buf); err != nil || string(buf) != "CONTRACT_WS_OK" {
		t.Fatalf("ws echo = %q err=%v", buf, err)
	}

	// Force revoke must complete < 2s and emit WS close code 1008.
	revStart := time.Now()
	if err := client.Revoke(ctx, "sb-contract-1", true); err != nil {
		t.Fatalf("Revoke(force=true): %v", err)
	}
	if elapsed := time.Since(revStart); elapsed >= 2*time.Second {
		t.Fatalf("Revoke took %v (>= 2s)", elapsed)
	}

	_ = wsConn.SetReadDeadline(time.Now().Add(time.Second))
	closeFrame := make([]byte, 4)
	if _, err := io.ReadFull(br, closeFrame); err != nil {
		t.Fatalf("expected WS 1008 close frame, got err: %v", err)
	}
	if closeFrame[0] != 0x88 || closeFrame[1] != 0x02 || closeFrame[2] != 0x03 || closeFrame[3] != 0xF0 {
		t.Fatalf("expected WS close frame 880203f0 (1008), got %x", closeFrame)
	}

	// 6. Verify /v1/metrics serves Prometheus format.
	mReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/v1/metrics", nil)
	mReq.Header.Set("Authorization", "Bearer "+apiKey)
	mResp, err := http.DefaultClient.Do(mReq)
	if err != nil {
		t.Fatal(err)
	}
	mBody, _ := io.ReadAll(mResp.Body)
	mResp.Body.Close()
	if mResp.StatusCode != 200 || !strings.Contains(string(mBody), "fusion_slots_total 4") {
		t.Fatalf("unexpected metrics: status=%d\n%s", mResp.StatusCode, mBody)
	}
}
