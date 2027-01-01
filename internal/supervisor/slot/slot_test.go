package slot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	southboundv1 "github.com/FusionSync/fusion-control/pkg/southbound/v1"
	"github.com/FusionSync/fusion-supervisor/internal/pkg/clock"
	pkgmetrics "github.com/FusionSync/fusion-supervisor/internal/pkg/metrics"
	"github.com/FusionSync/fusion-supervisor/internal/pkg/secret"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/config"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/probe"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/procs"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/sandbox"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/storage"
	profilesv1 "github.com/FusionSync/fusion-supervisor/profiles/v1"
)

func TestStateMachineTransitions(t *testing.T) {
	if err := ValidateTransition(southboundv1.SlotFree, southboundv1.SlotPreparing); err != nil {
		t.Fatalf("Free->Preparing should succeed: %v", err)
	}
	if err := ValidateTransition(southboundv1.SlotFree, southboundv1.SlotReady); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("Free->Ready should fail with ErrInvalidTransition, got %v", err)
	}
	if err := ValidateTransition(southboundv1.SlotStopping, southboundv1.SlotReady); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("Stopping->Ready should fail, got %v", err)
	}
}

func TestFourSignalIdleJudge(t *testing.T) {
	t0 := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	judge := NewIdleJudge(30*time.Minute, 60*time.Second, 100*time.Millisecond)

	idleSig := IdleSignals{
		ActiveTurns:     0,
		ActiveTerminals: 0,
		Draining:        false,
		LiveWS:          0,
		InflightHTTP:    0,
		LastByteAt:      t0,
		CPUDelta:        10 * time.Millisecond,
	}

	// Not past suspendAfter yet.
	if judge.Observe("sb1", idleSig, t0.Add(29*time.Minute)) {
		t.Fatal("should not drain before suspendAfter")
	}

	// First idle observation at +30m -> starts confirm window, does NOT drain yet.
	if judge.Observe("sb1", idleSig, t0.Add(30*time.Minute)) {
		t.Fatal("must require second confirmation before draining")
	}

	// Interrupt with active terminal at +30m30s -> resets confirmation window!
	busyTerm := idleSig
	busyTerm.ActiveTerminals = 1
	if judge.Observe("sb1", busyTerm, t0.Add(30*time.Minute+30*time.Second)) {
		t.Fatal("active terminal must prevent drain")
	}

	// Idle again at +31m -> new first observation, must not drain yet.
	if judge.Observe("sb1", idleSig, t0.Add(31*time.Minute)) {
		t.Fatal("reset confirmation window must require another 60s")
	}

	// High CPU spike prevents drain.
	highCPU := idleSig
	highCPU.CPUDelta = 500 * time.Millisecond
	if judge.Observe("sb1", highCPU, t0.Add(32*time.Minute)) {
		t.Fatal("high CPU delta must prevent drain")
	}

	// Two consecutive clean idle observations 60s apart -> drains!
	if judge.Observe("sb1", idleSig, t0.Add(33*time.Minute)) {
		t.Fatal("first check after CPU reset should not drain")
	}
	if !judge.Observe("sb1", idleSig, t0.Add(34*time.Minute)) {
		t.Fatal("second confirmation after 60s should trigger drain")
	}
}

type fakeSpawner struct {
	mu          sync.Mutex
	fd3Payloads [][]byte
	fd3Done     chan struct{}
	nextPID     int
}

func (f *fakeSpawner) Spawn(_ context.Context, spec procs.SpawnSpec) (procs.Group, error) {
	f.mu.Lock()
	f.nextPID++
	pid := 10000 + f.nextPID
	done := make(chan struct{})
	f.fd3Done = done
	f.mu.Unlock()

	if len(spec.ExtraFiles) > 0 && spec.ExtraFiles[0] != nil {
		dupFD, err := syscall.Dup(int(spec.ExtraFiles[0].Fd()))
		if err != nil {
			close(done)
			return procs.Group{}, err
		}
		dupFile := os.NewFile(uintptr(dupFD), "fd3-dup")
		go func() {
			defer close(done)
			defer dupFile.Close()
			if raw, err := io.ReadAll(dupFile); err == nil {
				f.mu.Lock()
				f.fd3Payloads = append(f.fd3Payloads, raw)
				f.mu.Unlock()
			}
		}()
	} else {
		close(done)
	}
	return procs.Group{PID: pid, PGID: pid}, nil
}

type fakeKiller struct {
	mu     sync.Mutex
	killed []int
}

func (k *fakeKiller) Terminate(_ context.Context, g procs.Group, _ time.Duration) error {
	return k.Kill(g)
}
func (k *fakeKiller) Kill(g procs.Group) error {
	k.mu.Lock()
	k.killed = append(k.killed, g.PID)
	k.mu.Unlock()
	return nil
}
func (k *fakeKiller) WaitEmpty(_ context.Context, _ procs.Group) error { return nil }

type fakeControl struct {
	mu       sync.Mutex
	snapshot southboundv1.RuntimeSnapshot
	drained  bool
	authBody []byte
}

func (c *fakeControl) RuntimeState(context.Context) (southboundv1.RuntimeSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshot, nil
}
func (c *fakeControl) Drain(context.Context) error {
	c.mu.Lock()
	c.drained = true
	c.snapshot.Draining = true
	c.mu.Unlock()
	return nil
}
func (c *fakeControl) Forward(_ context.Context, action southboundv1.ControlAction, body []byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if action == southboundv1.ControlAuth {
		c.authBody = append([]byte(nil), body...)
	}
	return []byte(`{"ok":true}`), nil
}

func TestSlotManagerLifecycleAndRevoke(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.Defaults()
	cfg.SlotsMax = 2
	cfg.Paths.StorageRoot = tmp + "/storage"
	cfg.Paths.RunDir = tmp + "/run"
	cfg.Timeouts.StartReady = 2 * time.Second
	cfg.Timeouts.RevokeDeadline = 2 * time.Second

	resolver, err := storage.NewResolver(cfg.Paths.StorageRoot)
	if err != nil {
		t.Fatal(err)
	}
	spawner := &fakeSpawner{}
	killer := &fakeKiller{}
	ctrl := &fakeControl{}
	revokedHookCalled := 0
	reg := pkgmetrics.NewRegistry()

	profReg, err := profilesv1.NewRegistry(profilesv1.Profile{
		APIVersion: profilesv1.APIVersionV1,
		Kind:       profilesv1.KindRuntimeProfile,
		Metadata:   profilesv1.Metadata{Name: "test-uds"},
		Command:    []string{"/opt/fusion/node/bin/node", "/opt/app/index.mjs"},
		Mounts: profilesv1.MountMapping{
			AppHome:   "/home/sandbox/.app",
			Workspace: "/home/sandbox/workspace",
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
			ReadinessTimeoutSeconds: 2,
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

	mgr := NewManager(Deps{
		Config:   cfg,
		Profiles: profReg,
		Probe: probe.Result{
			Level:        southboundv1.IsolationL1,
			Tier:         probe.TierR2,
			AllowedModes: []southboundv1.Mode{southboundv1.ModeCloudHost, southboundv1.ModeAutonomousAgent},
		},
		Storage: resolver,
		Locker:  storage.NewDirLocker(),
		Builder: sandbox.NewBuilder(cfg.Paths),
		Spawner: spawner,
		Killer:  killer,
		Clock:   clock.Real(),
		Metrics: reg,
		ControlFactory: func(string, secret.Secret) ControlClient {
			return ctrl
		},
		LogOutput: &bytes.Buffer{},
	})
	mgr.SetOnRevoke(func(string) int {
		revokedHookCalled++
		return 1
	})

	ctx := context.Background()
	s1, err := mgr.Ensure(ctx, southboundv1.EnsureRequest{
		InstanceID: "sb-alpha",
		Generation: 1,
		Profile:    "test-uds",
		Mode:       southboundv1.ModeCloudHost,
		Lease:      southboundv1.Lease{Epoch: 10, Holder: "pod-1"},
		Auth:       &southboundv1.AuthInjection{ControlPlaneURL: "https://cp.example", AccessToken: "tok-secret"},
	})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if s1.State != southboundv1.SlotReady || s1.Index != 0 || s1.Profile != "test-uds" {
		t.Fatalf("unexpected slot: %+v", s1)
	}

	// Unknown profile must be rejected with ErrInvalidProfile.
	if _, err := mgr.Ensure(ctx, southboundv1.EnsureRequest{
		InstanceID: "sb-unknown-prof",
		Generation: 1,
		Profile:    "does-not-exist",
		Mode:       southboundv1.ModeCloudHost,
		Lease:      southboundv1.Lease{Epoch: 1, Holder: "pod-1"},
	}); !errors.Is(err, ErrInvalidProfile) {
		t.Fatalf("expected ErrInvalidProfile, got %v", err)
	}

	// Verify fd3 payload contained v=1 and all three tokens.
	<-spawner.fd3Done
	spawner.mu.Lock()
	if len(spawner.fd3Payloads) != 1 {
		t.Fatalf("expected 1 fd3 payload, got %d", len(spawner.fd3Payloads))
	}
	var p Fd3Payload
	if err := json.Unmarshal(spawner.fd3Payloads[0], &p); err != nil {
		t.Fatalf("unmarshal fd3: %v", err)
	}
	spawner.mu.Unlock()
	if p.V != 1 || p.GatekeeperToken == "" || p.SupervisorToken == "" || p.InternalToken == "" {
		t.Fatalf("invalid fd3 payload: %+v", p)
	}

	// Idempotent Ensure returns same slot.
	s1Again, err := mgr.Ensure(ctx, southboundv1.EnsureRequest{
		InstanceID: "sb-alpha",
		Generation: 1,
		Mode:       southboundv1.ModeCloudHost,
		Lease:      southboundv1.Lease{Epoch: 10, Holder: "pod-1"},
	})
	if err != nil || s1Again.Index != s1.Index {
		t.Fatalf("idempotent Ensure failed: %+v %v", s1Again, err)
	}

	// Stale epoch rejected.
	if _, err := mgr.Ensure(ctx, southboundv1.EnsureRequest{
		InstanceID: "sb-alpha",
		Generation: 1,
		Mode:       southboundv1.ModeCloudHost,
		Lease:      southboundv1.Lease{Epoch: 9, Holder: "pod-old"},
	}); !errors.Is(err, ErrStaleEpoch) {
		t.Fatalf("expected ErrStaleEpoch, got %v", err)
	}

	// Revoke < 2s cuts connections and frees slot.
	start := time.Now()
	if err := mgr.Revoke(ctx, "sb-alpha"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("Revoke exceeded 2s")
	}
	if revokedHookCalled != 1 {
		t.Fatalf("expected revoke hook called once, got %d", revokedHookCalled)
	}
	if _, ok := mgr.Get("sb-alpha"); ok {
		t.Fatal("expected sb-alpha removed after Revoke")
	}
	if cap := mgr.Capacity(); cap.SlotsUsed != 0 || cap.SlotsWarm != 2 {
		t.Fatalf("unexpected capacity after revoke: %+v", cap)
	}
}

func TestSlotManagerProfileDrivenTCPAndRedaction(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.Defaults()
	cfg.SlotsMax = 2
	cfg.Paths.StorageRoot = tmp + "/storage"
	cfg.Paths.RunDir = tmp + "/run"
	cfg.Timeouts.StartReady = 2 * time.Second
	cfg.Timeouts.RevokeDeadline = 2 * time.Second

	resolver, err := storage.NewResolver(cfg.Paths.StorageRoot)
	if err != nil {
		t.Fatal(err)
	}

	profReg, err := profilesv1.NewRegistry(profilesv1.Profile{
		APIVersion: profilesv1.APIVersionV1,
		Kind:       profilesv1.KindRuntimeProfile,
		Metadata:   profilesv1.Metadata{Name: "web-tcp"},
		Command:    []string{"/usr/bin/env", "node", "/opt/web/server.mjs"},
		Env: map[string]string{
			"APP_HOME": "{{.Mounts.AppHome}}",
			"PORT":     "{{.IngressPort}}",
		},
		EnvSecrets: []profilesv1.EnvSecretRef{
			{Name: "APP_TOKEN_FILE", Secret: profilesv1.SecretIngressToken},
		},
		Mounts: profilesv1.MountMapping{
			AppHome:   "/home/sandbox/.customapp",
			Workspace: "/home/sandbox/workspace",
		},
		Ingress: profilesv1.IngressSpec{
			Type: profilesv1.IngressTCP,
			Port: 0,
			Auth: profilesv1.IngressAuthNone,
		},
		HealthCheck: profilesv1.HealthCheckSpec{
			Type:                    profilesv1.HealthCheckExec,
			Command:                 []string{"/bin/true"},
			ReadinessTimeoutSeconds: 2,
		},
		Secrets: profilesv1.SecretDeliverySpec{
			Files: []profilesv1.SecretFileSpec{
				{Path: "/run/fusion/slot/secrets/ingress.token", Secret: profilesv1.SecretIngressToken, Mode: "0600"},
			},
		},
		MaskedPaths: []profilesv1.MaskedPath{
			{Mount: "app-home", Path: "secret.key", Kind: profilesv1.MaskROBindEmpty},
		},
		LogRedaction: []profilesv1.RedactionRule{
			{Name: "custom-cookie", Pattern: `(custom-cookie=)[^;\s]+`, Replacement: "${1}[REDACTED]"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var capturedSpec procs.SpawnSpec
	var logBuf bytes.Buffer
	spawner := &capturingSpawner{
		onSpawn: func(spec procs.SpawnSpec) {
			capturedSpec = spec
			if spec.Stdout != nil {
				spec.Stdout([]byte("set custom-cookie=SUPERSECRET99; Path=/\n"))
			}
		},
	}
	killer := &fakeKiller{}

	mgr := NewManager(Deps{
		Config:   cfg,
		Profiles: profReg,
		Probe: probe.Result{
			Level:        southboundv1.IsolationL1,
			Tier:         probe.TierR2,
			AllowedModes: []southboundv1.Mode{southboundv1.ModeCloudHost},
		},
		Storage:   resolver,
		Locker:    storage.NewDirLocker(),
		Builder:   sandbox.NewBuilder(cfg.Paths),
		Spawner:   spawner,
		Killer:    killer,
		Clock:     clock.Real(),
		LogOutput: &logBuf,
	})

	sl, err := mgr.Ensure(context.Background(), southboundv1.EnsureRequest{
		InstanceID: "sb-tcp-1",
		Generation: 1,
		Profile:    "web-tcp",
		Mode:       southboundv1.ModeCloudHost,
		Lease:      southboundv1.Lease{Epoch: 1, Holder: "pod-1"},
	})
	if err != nil {
		t.Fatalf("Ensure web-tcp: %v", err)
	}
	if sl.Profile != "web-tcp" || sl.IngressType != profilesv1.IngressTCP || sl.IngressAddr == "" {
		t.Fatalf("unexpected tcp slot: %+v", sl)
	}

	// Verify profile-specific mount target, masks env, secret file path env, and log redaction.
	envJoined := string(bytes.Join(toByteSlices(capturedSpec.Env), []byte("\n")))
	for _, want := range []string{
		"APP_HOME=/home/sandbox/.customapp",
		"APP_TOKEN_FILE=/run/fusion/slot/secrets/ingress.token",
		"FUSION_INNER_BWRAP_MASKS=ro-bind-empty:/home/sandbox/.customapp/secret.key",
		"FUSION_PROFILE=web-tcp",
	} {
		if !bytes.Contains([]byte(envJoined), []byte(want)) {
			t.Fatalf("spawn env missing %q:\n%s", want, envJoined)
		}
	}
	if bytes.Contains(logBuf.Bytes(), []byte("SUPERSECRET99")) || !bytes.Contains(logBuf.Bytes(), []byte("custom-cookie=[REDACTED]")) {
		t.Fatalf("profile log redaction failed: %q", logBuf.String())
	}

	// Verify ProxyTarget has auth=none and zero token.
	pt, err := mgr.ProxyTarget("sb-tcp-1")
	if err != nil || pt.Auth != profilesv1.IngressAuthNone || !pt.Token.IsZero() {
		t.Fatalf("unexpected ProxyTarget: %+v err=%v", pt, err)
	}

	// Verify secret file created in hostRunDir and removed on Revoke.
	secretHostFile := cfg.Paths.RunDir + "/0/secrets/ingress.token"
	if info, err := os.Stat(secretHostFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 secret file at %s, err=%v", secretHostFile, err)
	}
	if err := mgr.Revoke(context.Background(), "sb-tcp-1"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if _, err := os.Stat(secretHostFile); !os.IsNotExist(err) {
		t.Fatalf("expected secret file removed on Revoke, err=%v", err)
	}
}

type capturingSpawner struct {
	onSpawn func(procs.SpawnSpec)
}

func (c *capturingSpawner) Spawn(_ context.Context, spec procs.SpawnSpec) (procs.Group, error) {
	if c.onSpawn != nil {
		c.onSpawn(spec)
	}
	return procs.Group{PID: 20001, PGID: 20001}, nil
}

func toByteSlices(ss []string) [][]byte {
	out := make([][]byte, len(ss))
	for i, s := range ss {
		out[i] = []byte(s)
	}
	return out
}
