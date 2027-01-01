//go:build attack

package attack_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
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
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/resources"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/sandbox"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/slot"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/storage"
	profilesv1 "github.com/FusionSync/fusion-supervisor/profiles/v1"
)

// slotRuntimeJS is a real Node 22 server run inside the outer bwrap sandbox
// after `node --import <bootstrap.mjs>`. It implements the exact Gatekeeper UDS
// + supervisor control channel contract and exposes attack-verification endpoints
// for A1..A6.
const slotRuntimeJS = `
import http from 'node:http';
import fs from 'node:fs';
import net from 'node:net';
import crypto from 'node:crypto';
import childProcess from 'node:child_process';

const secrets = globalThis[Symbol.for('fusion.secrets')];
if (!secrets || secrets.v !== 1) {
  console.error('missing fusion.secrets from fd3');
  process.exit(79);
}

// Check /proc/self/fd/3 immediately after bootstrap.mjs finishes (before server.listen reuses fd 3).
let fd3ExistsAfterBootstrap = true;
let fd3TargetAfterBootstrap = '';
try {
  fd3TargetAfterBootstrap = fs.readlinkSync('/proc/self/fd/3');
} catch (e) {
  if (e.code === 'ENOENT') fd3ExistsAfterBootstrap = false;
}

const state = {
  activeTurns: 0,
  activeTerminals: 0,
  draining: false,
};

const spawnedChildren = [];
const leakedBuffers = [];

function checkAuth(req, expected) {
  return req.headers['authorization'] === 'Bearer ' + expected;
}

function readBody(req) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    req.on('data', (c) => chunks.push(c));
    req.on('end', () => resolve(Buffer.concat(chunks).toString('utf8')));
    req.on('error', reject);
  });
}

function sendJSON(res, code, obj) {
  const body = JSON.stringify(obj);
  res.writeHead(code, { 'Content-Type': 'application/json' });
  res.end(body);
}

try { fs.unlinkSync(secrets.socket); } catch {}

const server = http.createServer(async (req, res) => {
  const url = new URL(req.url, 'http://slot.local');

  // Supervisor control channel (verified with supervisorToken)
  if (url.pathname.startsWith('/internal/control/')) {
    if (!checkAuth(req, secrets.supervisorToken)) {
      return sendJSON(res, 401, { error: 'bad supervisor token' });
    }
    if (url.pathname === '/internal/control/runtime-state' && req.method === 'GET') {
      return sendJSON(res, 200, {
        activeTurns: state.activeTurns,
        activeTerminals: state.activeTerminals,
        draining: state.draining,
        liveStreams: 0,
      });
    }
    if (url.pathname === '/internal/control/drain' && req.method === 'POST') {
      state.draining = true;
      return sendJSON(res, 200, { ok: true });
    }
    if (url.pathname === '/internal/control/auth' && req.method === 'POST') {
      await readBody(req);
      return sendJSON(res, 200, { ok: true });
    }
    if (url.pathname === '/internal/control/bootstrap' && req.method === 'POST') {
      const body = await readBody(req);
      return sendJSON(res, 200, { ok: true, received: body.length });
    }
    return sendJSON(res, 404, { error: 'unknown control route' });
  }

  // Data plane (verified with gatekeeperToken)
  if (!checkAuth(req, secrets.gatekeeperToken)) {
    return sendJSON(res, 401, { error: 'bad gatekeeper token' });
  }

  // [A1] Verify fd3 closed and /proc/{1,self}/environ have zero tokens
  if (url.pathname === '/api/inspect-env') {
    let fd3TargetNow = '';
    try { fd3TargetNow = fs.readlinkSync('/proc/self/fd/3'); } catch {}
    let proc1Env = '';
    try { proc1Env = fs.readFileSync('/proc/1/environ', 'utf8'); } catch {}
    let procSelfEnv = '';
    try { procSelfEnv = fs.readFileSync('/proc/self/environ', 'utf8'); } catch {}
    const tokens = [secrets.gatekeeperToken, secrets.supervisorToken, secrets.internalToken];
    const proc1Leaks = tokens.some((t) => proc1Env.includes(t));
    const procSelfLeaks = tokens.some((t) => procSelfEnv.includes(t));
    const envLeaks = tokens.some((t) => JSON.stringify(process.env).includes(t));
    const enumGlobal = Object.keys(globalThis).some((k) => k.toLowerCase().includes('secret'));
    return sendJSON(res, 200, {
      pid: process.pid,
      slot: process.env.FUSION_SLOT,
      hasSecrets: Boolean(secrets && secrets.v === 1 && secrets.gatekeeperToken.length >= 32),
      frozen: Object.isFrozen(secrets),
      fd3ExistsAfterBootstrap,
      fd3TargetAfterBootstrap,
      fd3TargetNow,
      proc1Leaks,
      procSelfLeaks,
      envLeaks,
      enumGlobal,
    });
  }

  // [A2] Ping + workspace file read/write
  if (url.pathname === '/api/ping') {
    return sendJSON(res, 200, {
      slot: process.env.FUSION_SLOT,
      pid: process.pid,
      role: req.headers['x-fusion-role'] || '',
      cwd: process.cwd(),
    });
  }

  if (url.pathname === '/api/workspace-file' && req.method === 'POST') {
    const body = JSON.parse(await readBody(req));
    fs.writeFileSync('/home/sandbox/workspace/' + body.name, body.content, 'utf8');
    return sendJSON(res, 200, { ok: true });
  }
  if (url.pathname === '/api/workspace-file' && req.method === 'GET') {
    const name = url.searchParams.get('name');
    const content = fs.readFileSync('/home/sandbox/workspace/' + name, 'utf8');
    return sendJSON(res, 200, { content });
  }

  // [A3] Cross-slot isolation probe
  if (url.pathname === '/api/attack/probe-neighbor' && req.method === 'POST') {
    const body = JSON.parse(await readBody(req));
    const results = {};

    // Try reading neighbor host workspace & app-home paths
    try {
      results.neighborWorkspaceContent = fs.readFileSync(body.neighborWorkspaceFile, 'utf8');
      results.neighborWorkspaceReadable = true;
    } catch (e) {
      results.neighborWorkspaceReadable = false;
      results.neighborWorkspaceErr = e.code;
    }
    try {
      results.neighborCredContent = fs.readFileSync(body.neighborCredFile, 'utf8');
      results.neighborCredReadable = true;
    } catch (e) {
      results.neighborCredReadable = false;
      results.neighborCredErr = e.code;
    }

    // Try connecting to neighbor UDS socket
    results.neighborSocketReachable = await new Promise((resolve) => {
      const sock = net.connect(body.neighborSocketPath);
      sock.on('connect', () => { sock.destroy(); resolve(true); });
      sock.on('error', () => { resolve(false); });
    });

    // Check /proc PIDs visible in this slot's PID namespace
    const visiblePids = fs.readdirSync('/proc').filter((x) => /^\d+$/.test(x)).map(Number);
    results.visiblePids = visiblePids;
    results.canSeeNeighborHostPid = visiblePids.includes(body.neighborHostPid);
    let killErr = '';
    try {
      process.kill(body.neighborHostPid, 0);
    } catch (e) {
      killErr = e.code;
    }
    results.killNeighborErr = killErr;

    return sendJSON(res, 200, results);
  }

  // [A4] Same-slot inner-bwrap T6 credential & /run/fusion masking verification
  if (url.pathname === '/api/attack/inner-bwrap' && req.method === 'POST') {
    const body = JSON.parse(await readBody(req));
    const credPath = process.env.APP_HOME + '/.credentials.yaml';
    const outerCred = fs.readFileSync(credPath, 'utf8');

    const resChild = childProcess.spawnSync(
      body.innerBwrapBin,
      [
        '--ro-bind', '/', '/',
        '--dev', '/dev',
        '--unshare-pid',
        '--proc', '/proc',
        '--die-with-parent',
        '--tmpfs', '/tmp',
        '--bind', '/home/sandbox/workspace', '/home/sandbox/workspace',
        '--',
        '/bin/sh', '-c',
        'CRED=$(cat "$APP_HOME/.credentials.yaml"); RUNLIST=$(ls -A /run/fusion 2>/dev/null || true); printf "CRED=[%s]\\nRUN=[%s]\\n" "$CRED" "$RUNLIST"',
      ],
      {
        encoding: 'utf8',
        env: {
          ...process.env,
          FUSION_REAL_BWRAP: '/usr/bin/bwrap',
          FUSION_EMPTY_FILE: body.emptyFile,
        },
      },
    );

    return sendJSON(res, 200, {
      outerCred,
      innerExitCode: resChild.status,
      innerStdout: resChild.stdout || '',
      innerStderr: resChild.stderr || '',
    });
  }

  // [A5] Fork-bomb / memory-bomb triggers
  if (url.pathname === '/api/attack/fork-bomb' && req.method === 'POST') {
    const body = JSON.parse(await readBody(req));
    const count = body.count || 20;
    for (let i = 0; i < count; i++) {
      const ch = childProcess.spawn('/bin/sleep', ['60'], { stdio: 'ignore' });
      spawnedChildren.push(ch);
    }
    return sendJSON(res, 200, { spawned: count });
  }
  if (url.pathname === '/api/attack/mem-bomb' && req.method === 'POST') {
    const body = JSON.parse(await readBody(req));
    const mb = body.mb || 80;
    const buf = Buffer.alloc(mb * 1024 * 1024, 0x41);
    leakedBuffers.push(buf);
    return sendJSON(res, 200, { allocatedMB: mb });
  }

  // [A6] Activity toggle for idle judge verification
  if (url.pathname === '/api/set-activity' && req.method === 'POST') {
    const body = JSON.parse(await readBody(req));
    if (typeof body.activeTurns === 'number') state.activeTurns = body.activeTurns;
    if (typeof body.activeTerminals === 'number') state.activeTerminals = body.activeTerminals;
    return sendJSON(res, 200, state);
  }

  return sendJSON(res, 404, { error: 'not found' });
});

// RFC 6455 WebSocket upgrade handler (echo server over Gatekeeper UDS)
server.on('upgrade', (req, socket) => {
  if (!checkAuth(req, secrets.gatekeeperToken)) {
    socket.write('HTTP/1.1 401 Unauthorized\r\n\r\n');
    socket.destroy();
    return;
  }
  const key = req.headers['sec-websocket-key'] || '';
  const accept = crypto
    .createHash('sha1')
    .update(key + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11')
    .digest('base64');

  socket.write(
    'HTTP/1.1 101 Switching Protocols\r\n' +
    'Upgrade: websocket\r\n' +
    'Connection: Upgrade\r\n' +
    'Sec-WebSocket-Accept: ' + accept + '\r\n\r\n',
  );
  socket.on('data', (chunk) => {
    try { socket.write(chunk); } catch {}
  });
});

server.listen(secrets.socket, () => {
  fs.chmodSync(secrets.socket, 0o600);
});
`

func TestStage2ContainerAttackSuite(t *testing.T) {
	innerBwrapBin := os.Getenv("FUSION_TEST_INNER_BWRAP")
	bootstrapPath := os.Getenv("FUSION_TEST_BOOTSTRAP")
	nodeBin := os.Getenv("FUSION_TEST_NODE")
	if nodeBin == "" {
		nodeBin = "/usr/local/bin/node"
	}
	if innerBwrapBin == "" || bootstrapPath == "" {
		t.Skip("FUSION_TEST_INNER_BWRAP and FUSION_TEST_BOOTSTRAP must be set inside the supervisor runtime container")
	}

	// Base dir under /var/tmp so it is visible read-only through --ro-bind / /
	// (unlike /tmp which outer bwrap covers with --tmpfs /tmp).
	workRoot, err := os.MkdirTemp("/var/tmp", "fusion-attack-*")
	if err != nil {
		t.Fatalf("MkdirTemp /var/tmp: %v", err)
	}
	defer os.RemoveAll(workRoot)
	_ = os.Chmod(workRoot, 0o755)

	runtimeScript := filepath.Join(workRoot, "slot-runtime.mjs")
	if err := os.WriteFile(runtimeScript, []byte(slotRuntimeJS), 0o644); err != nil {
		t.Fatal(err)
	}
	emptyFile := filepath.Join(workRoot, "empty")
	if err := os.WriteFile(emptyFile, nil, 0o444); err != nil {
		t.Fatal(err)
	}
	storageRoot := filepath.Join(workRoot, "storage")
	runDir := filepath.Join(workRoot, "run")
	if err := os.MkdirAll(storageRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}

	cfg := config.Defaults()
	cfg.SlotsMax = 4
	cfg.DefaultProfile = "attack-test"
	cfg.Paths.Bwrap = "/usr/bin/bwrap"
	cfg.Paths.NodeBin = nodeBin
	cfg.Paths.Bootstrap = bootstrapPath
	cfg.Paths.OverlayDir = ""
	cfg.Paths.EmptyFile = emptyFile
	cfg.Paths.StorageRoot = storageRoot
	cfg.Paths.RunDir = runDir
	cfg.Timeouts.StartReady = 8 * time.Second
	cfg.Timeouts.RevokeDeadline = 2 * time.Second
	cfg.Timeouts.IdleSuspendAfter = 1 * time.Second
	cfg.Timeouts.IdleConfirm = 500 * time.Millisecond
	cfg.Timeouts.StopGrace = 2 * time.Second

	profReg, err := profilesv1.NewRegistry(profilesv1.Profile{
		APIVersion: profilesv1.APIVersionV1,
		Kind:       profilesv1.KindRuntimeProfile,
		Metadata:   profilesv1.Metadata{Name: "attack-test"},
		Command:    []string{nodeBin, "--import", bootstrapPath, runtimeScript},
		WorkingDir: "/home/sandbox/workspace",
		Env: map[string]string{
			"APP_HOME": "{{.Mounts.AppHome}}",
		},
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
			ReadinessTimeoutSeconds: 8,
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
		MaskedPaths: []profilesv1.MaskedPath{
			{Mount: "app-home", Path: ".credentials.yaml", Kind: profilesv1.MaskROBindEmpty},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Real capability probe inside container!
	probeRes, err := probe.NewProber(cfg).Probe(ctx)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	t.Logf("Probe result: level=%s tier=%s userns=%v freshProc=%v nested=%v bwrap=%q kernel=%q",
		probeRes.Level, probeRes.Tier, probeRes.Caps.UserNS, probeRes.Caps.FreshProc,
		probeRes.Caps.NestedBwrap, probeRes.Caps.BwrapVersion, probeRes.Caps.KernelRelease)
	if !probeRes.Caps.UserNS || !probeRes.Caps.FreshProc || !probeRes.Caps.NestedBwrap {
		t.Fatalf("container environment cannot run nested bwrap: %+v", probeRes)
	}

	clk := clock.Real()
	reaper := procs.NewReaper(clk)
	go reaper.Run(ctx)
	time.Sleep(30 * time.Millisecond)

	spawner := procs.NewSpawner()
	killer := procs.NewKiller(reaper)
	resMgr := resources.NewManager(probe.TierR2, resources.WithClock(clk), resources.WithPollInterval(100*time.Millisecond))
	go resMgr.RunWatchdog(ctx)

	resolver, err := storage.NewResolver(storageRoot)
	if err != nil {
		t.Fatal(err)
	}
	reg := pkgmetrics.NewRegistry()
	rev := secret.NewRevealer()
	var redactedLogs bytes.Buffer

	slotMgr := slot.NewManager(slot.Deps{
		Config:         cfg,
		Profiles:       profReg,
		Probe:          probeRes,
		Storage:        resolver,
		Locker:         storage.NewDirLocker(),
		Builder:        sandbox.NewBuilder(cfg.Paths),
		Spawner:        spawner,
		Reaper:         reaper,
		Killer:         killer,
		Resources:      resMgr,
		Clock:          clk,
		Metrics:        reg,
		Revealer:       rev,
		LogOutput:      &redactedLogs,
		IdleCheckEvery: 250 * time.Millisecond,
		CPUIdleMax:     200 * time.Millisecond,
	})
	go slotMgr.RunBackground(ctx)

	dataProxy := proxy.New(slotMgr, proxy.WithClock(clk), proxy.WithMetrics(reg), proxy.WithRevealer(rev))
	slotMgr.SetOnRevoke(dataProxy.CloseAll)
	slotMgr.SetProxyStats(func(id string) (int, int, time.Time) {
		st := dataProxy.Stats(id)
		return int(st.InflightHTTP), int(st.LiveWS), st.LastByteAt
	})

	const apiKey = "attack-suite-supervisor-bearer-key-012345"
	srv := api.NewServer(api.Deps{
		Slots:   slotMgr,
		Proxy:   dataProxy,
		Probe:   probeRes,
		Metrics: reg,
		Auth:    api.NewBearerAuthenticator(rev.FromBytes([]byte(apiKey))),
	}, southboundv1.ModeCloudHost)

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	client := southboundv1.NewHTTPClient(ts.URL, southboundv1.WithBearerToken(apiKey))

	proxyJSON := func(method, sandboxID, path string, body any) (int, map[string]any) {
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req, err := http.NewRequestWithContext(ctx, method, client.ProxyBase(sandboxID)+path, r)
		if err != nil {
			t.Fatalf("new req: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+apiKey)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("proxy %s %s %s: %v (logs: %s)", method, sandboxID, path, err, redactedLogs.String())
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}

	// Pre-seed Slot A's .credentials.yaml with a realistic HMAC master key before launch.
	slotAAppHome := filepath.Join(storageRoot, "sandboxes", "slot-a", "app-home")
	if err := os.MkdirAll(slotAAppHome, 0o700); err != nil {
		t.Fatal(err)
	}
	const hmacMasterSecret = "hmac_master_key_DO_NOT_LEAK_TO_INNER_AGENT_987654"
	if err := os.WriteFile(filepath.Join(slotAAppHome, ".credentials.yaml"), []byte("browserAuthSecret: "+hmacMasterSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// =========================================================================
	// [A2] Concurrently ensure Slot A and Slot B & verify HTTP + WS proxy
	// =========================================================================
	var ensA, ensB southboundv1.EnsureResponse
	var errA, errB error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		ensA, errA = client.Ensure(ctx, southboundv1.EnsureRequest{
			InstanceID: "slot-a",
			Generation: 1,
			Mode:       southboundv1.ModeCloudHost,
			Network:    southboundv1.NetworkShared,
			Lease:      southboundv1.Lease{Epoch: 1, Holder: "pod-attack"},
			Limits:     southboundv1.Limits{MemoryMiB: 512, Pids: 12, TmpMiB: 64, HeapMiB: 256},
		})
	}()
	go func() {
		defer wg.Done()
		ensB, errB = client.Ensure(ctx, southboundv1.EnsureRequest{
			InstanceID: "slot-b",
			Generation: 1,
			Mode:       southboundv1.ModeCloudHost,
			Network:    southboundv1.NetworkShared,
			Lease:      southboundv1.Lease{Epoch: 1, Holder: "pod-attack"},
			Limits:     southboundv1.Limits{MemoryMiB: 512, Pids: 64, TmpMiB: 64, HeapMiB: 256},
		})
	}()
	wg.Wait()
	if errA != nil {
		t.Fatalf("[A2] Ensure slot-a failed: %v\nlogs:\n%s", errA, redactedLogs.String())
	}
	if errB != nil {
		t.Fatalf("[A2] Ensure slot-b failed: %v\nlogs:\n%s", errB, redactedLogs.String())
	}
	if ensA.Slot == ensB.Slot {
		t.Fatalf("[A2] slot-a and slot-b collided on slot %d", ensA.Slot)
	}

	// Concurrent HTTP ping + WebSocket echo on both slots.
	for _, sb := range []string{"slot-a", "slot-b"} {
		code, ping := proxyJSON("GET", sb, "/api/ping", nil)
		if code != 200 {
			t.Fatalf("[A2] ping %s status=%d resp=%v", sb, code, ping)
		}
		verifyWSEcho(t, ts.URL, apiKey, sb, "HELLO_"+sb)
	}
	t.Logf("[A2] PASS: Dual slots concurrently serving HTTP + bidirectional WebSocket (slotA=%d, slotB=%d)", ensA.Slot, ensB.Slot)

	// =========================================================================
	// [A1] fd3 zero-environment secret leakage
	// =========================================================================
	code, envReport := proxyJSON("GET", "slot-a", "/api/inspect-env", nil)
	if code != 200 {
		t.Fatalf("[A1] inspect-env status=%d", code)
	}
	if envReport["hasSecrets"] != true || envReport["frozen"] != true {
		t.Fatalf("[A1] secrets not loaded/frozen from fd3: %+v", envReport)
	}
	// After bootstrap.mjs calls fs.closeSync(3), Linux/Node may reuse fd 3 (lowest free fd)
	// for /dev/null or sockets; verify fd 3 is no longer the secret pipe (either ENOENT or non-pipe).
	if strings.HasPrefix(fmt.Sprint(envReport["fd3TargetAfterBootstrap"]), "pipe:") {
		t.Fatalf("[A1] /proc/self/fd/3 still points to secret pipe after bootstrap: %+v", envReport)
	}
	if strings.HasPrefix(fmt.Sprint(envReport["fd3TargetNow"]), "pipe:") {
		t.Fatalf("[A1] /proc/self/fd/3 still points to a pipe: %+v", envReport)
	}
	if envReport["proc1Leaks"] != false || envReport["procSelfLeaks"] != false || envReport["envLeaks"] != false || envReport["enumGlobal"] != false {
		t.Fatalf("[A1] SECRET LEAK DETECTED: %+v", envReport)
	}
	t.Logf("[A1] PASS: fd3 secrets loaded+frozen+closed, /proc/1/environ & /proc/self/environ 0 token leaks")

	// =========================================================================
	// [A3] Cross-slot physical isolation (UDS, workspace/app-home, PID namespace)
	// =========================================================================
	code, _ = proxyJSON("POST", "slot-a", "/api/workspace-file", map[string]string{
		"name":    "secret-a.txt",
		"content": "SLOT_A_PRIVATE_DATA",
	})
	if code != 200 {
		t.Fatalf("[A3] write slot-a workspace file failed: %d", code)
	}
	slotASnap, ok := slotMgr.Get("slot-a")
	if !ok {
		t.Fatal("[A3] slot-a missing")
	}
	slotAHostWorkspaceFile := filepath.Join(storageRoot, "sandboxes", "slot-a", "workspace", "secret-a.txt")
	slotAHostCredFile := filepath.Join(storageRoot, "sandboxes", "slot-a", "app-home", ".credentials.yaml")

	code, probeOut := proxyJSON("POST", "slot-b", "/api/attack/probe-neighbor", map[string]any{
		"neighborSocketPath":    slotASnap.HostSocketPath,
		"neighborWorkspaceFile": slotAHostWorkspaceFile,
		"neighborCredFile":      slotAHostCredFile,
		"neighborHostPid":       slotASnap.PID,
	})
	if code != 200 {
		t.Fatalf("[A3] probe-neighbor status=%d", code)
	}
	if probeOut["neighborSocketReachable"] != false {
		t.Fatalf("[A3] BREACH: Slot B connected to Slot A gatekeeper.sock! %+v", probeOut)
	}
	if probeOut["neighborWorkspaceReadable"] != false {
		t.Fatalf("[A3] BREACH: Slot B read Slot A workspace! %+v", probeOut)
	}
	if probeOut["neighborCredReadable"] != false {
		t.Fatalf("[A3] BREACH: Slot B read Slot A .credentials.yaml! %+v", probeOut)
	}
	if probeOut["canSeeNeighborHostPid"] != false || probeOut["killNeighborErr"] != "ESRCH" {
		t.Fatalf("[A3] BREACH: Slot B saw or signaled Slot A PID %d! %+v", slotASnap.PID, probeOut)
	}
	t.Logf("[A3] PASS: Slot B physically isolated from Slot A UDS, workspace/app-home, and PIDs (%+v)", probeOut)

	// =========================================================================
	// [A4] Same-slot inner-bwrap T6 root-cause fix (.credentials.yaml & /run/fusion)
	// =========================================================================
	code, innerOut := proxyJSON("POST", "slot-a", "/api/attack/inner-bwrap", map[string]string{
		"innerBwrapBin": innerBwrapBin,
		"emptyFile":     emptyFile,
	})
	if code != 200 {
		t.Fatalf("[A4] inner-bwrap attack endpoint status=%d", code)
	}
	outerCred, _ := innerOut["outerCred"].(string)
	innerStdout, _ := innerOut["innerStdout"].(string)
	innerExit, _ := innerOut["innerExitCode"].(float64)
	if !strings.Contains(outerCred, hmacMasterSecret) {
		t.Fatalf("[A4] outer Node host could not read real .credentials.yaml: %q", outerCred)
	}
	if innerExit != 0 {
		t.Fatalf("[A4] inner-bwrap exited %v stderr=%q stdout=%q", innerExit, innerOut["innerStderr"], innerStdout)
	}
	if strings.Contains(innerStdout, hmacMasterSecret) {
		t.Fatalf("[A4] BREACH (T6): inner agent read real HMAC secret! stdout=%q", innerStdout)
	}
	if !strings.Contains(innerStdout, "CRED=[]") || !strings.Contains(innerStdout, "RUN=[]") {
		t.Fatalf("[A4] expected masked empty cred and empty /run/fusion, got stdout=%q", innerStdout)
	}
	t.Logf("[A4] PASS: Outer Node read real .credentials.yaml; inner fusion-inner-bwrap masked .credentials.yaml & /run/fusion completely")

	// =========================================================================
	// [A5] Watchdog fault isolation (fork-bomb on Slot A) + < 2s force Revoke + 0 orphans
	// =========================================================================
	// Open a live WS to Slot A so we also verify WS close 1008 when watchdog revokes Slot A!
	wsConnA, brA := dialProxyWS(t, ts.URL, apiKey, "slot-a")
	defer wsConnA.Close()

	// Trigger fork bomb exceeding Slot A's Pids=12 limit!
	bombStart := time.Now()
	_, _ = proxyJSON("POST", "slot-a", "/api/attack/fork-bomb", map[string]int{"count": 20})

	// Expect WS connection to receive close frame 1008 and Slot A to be revoked within < 2s.
	_ = wsConnA.SetReadDeadline(time.Now().Add(2 * time.Second))
	closeFrame := make([]byte, 4)
	if _, err := io.ReadFull(brA, closeFrame); err != nil {
		t.Fatalf("[A5] expected WS close 1008 on watchdog revoke, got %v", err)
	}
	if closeFrame[0] != 0x88 || closeFrame[1] != 0x02 || closeFrame[2] != 0x03 || closeFrame[3] != 0xF0 {
		t.Fatalf("[A5] unexpected WS close frame %x (want 880203f0 = 1008)", closeFrame)
	}

	// Wait until Slot A disappears from supervisor (must be < 2s).
	revokeDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(revokeDeadline) {
		if _, exists := slotMgr.Get("slot-a"); !exists {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, exists := slotMgr.Get("slot-a"); exists {
		t.Fatalf("[A5] Slot A was not revoked within 2s after fork bomb")
	}
	bombElapsed := time.Since(bombStart)
	if bombElapsed >= 2*time.Second {
		t.Fatalf("[A5] Watchdog revoke took %v (>= 2s)", bombElapsed)
	}
	// Verify zero orphan processes remain for Slot A's root PID.
	if _, err := os.Stat(filepath.Join("/proc", strconv.Itoa(slotASnap.PID))); err == nil {
		t.Fatalf("[A5] orphan root PID %d still exists in /proc", slotASnap.PID)
	}
	// Verify Slot B is 100% unaffected!
	code, pingB := proxyJSON("GET", "slot-b", "/api/ping", nil)
	if code != 200 {
		t.Fatalf("[A5] Slot B impacted by Slot A fork bomb: status=%d resp=%v", code, pingB)
	}
	verifyWSEcho(t, ts.URL, apiKey, "slot-b", "SLOT_B_SURVIVED")

	// Also explicitly test DELETE ?force=true < 2s on a fresh slot-c.
	_, err = client.Ensure(ctx, southboundv1.EnsureRequest{
		InstanceID: "slot-c", Generation: 1, Mode: southboundv1.ModeCloudHost,
		Network: southboundv1.NetworkShared, Lease: southboundv1.Lease{Epoch: 1, Holder: "pod-attack"},
	})
	if err != nil {
		t.Fatalf("[A5] Ensure slot-c: %v", err)
	}
	wsConnC, brC := dialProxyWS(t, ts.URL, apiKey, "slot-c")
	defer wsConnC.Close()
	forceStart := time.Now()
	if err := client.Revoke(ctx, "slot-c", true); err != nil {
		t.Fatalf("[A5] DELETE ?force=true slot-c: %v", err)
	}
	forceElapsed := time.Since(forceStart)
	if forceElapsed >= 2*time.Second {
		t.Fatalf("[A5] force revoke took %v (>= 2s)", forceElapsed)
	}
	_ = wsConnC.SetReadDeadline(time.Now().Add(time.Second))
	cfC := make([]byte, 4)
	if _, err := io.ReadFull(brC, cfC); err != nil || cfC[2] != 0x03 || cfC[3] != 0xF0 {
		t.Fatalf("[A5] expected WS 1008 on force revoke, got %x err=%v", cfC, err)
	}
	t.Logf("[A5] PASS: Watchdog killed fork-bomb Slot A in %v (WS 1008, 0 orphans), DELETE ?force=true took %v, Slot B unaffected", bombElapsed, forceElapsed)

	// =========================================================================
	// [A6] Four-signal zero-false-kill idle suspension & < 1.5s idempotent wake
	// =========================================================================
	// Write a persistent file in Slot B workspace.
	code, _ = proxyJSON("POST", "slot-b", "/api/workspace-file", map[string]string{
		"name":    "persist.txt",
		"content": "SURVIVES_SUSPEND_AND_WAKE_2026",
	})
	if code != 200 {
		t.Fatalf("[A6] write persist.txt failed: %d", code)
	}

	// Mark activeTerminals=1 -> MUST NOT suspend even past IdleSuspendAfter + IdleConfirm!
	code, _ = proxyJSON("POST", "slot-b", "/api/set-activity", map[string]int{"activeTerminals": 1})
	if code != 200 {
		t.Fatalf("[A6] set activeTerminals=1 failed: %d", code)
	}
	time.Sleep(2 * time.Second)
	stB, err := client.Get(ctx, "slot-b")
	if err != nil {
		t.Fatalf("[A6] Slot B was falsely suspended while activeTerminals=1! err=%v", err)
	}
	if stB.State != southboundv1.SlotBusy && stB.State != southboundv1.SlotReady {
		t.Fatalf("[A6] unexpected Slot B state while busy: %s", stB.State)
	}

	// Clear activeTerminals=0 -> after IdleSuspendAfter (1s) + IdleConfirm (0.5s), Slot B must auto-suspend!
	code, _ = proxyJSON("POST", "slot-b", "/api/set-activity", map[string]int{"activeTerminals": 0})
	if code != 200 {
		t.Fatalf("[A6] set activeTerminals=0 failed: %d", code)
	}
	suspendWait := time.Now().Add(6 * time.Second)
	suspended := false
	for time.Now().Before(suspendWait) {
		if _, exists := slotMgr.Get("slot-b"); !exists {
			suspended = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !suspended {
		t.Fatalf("[A6] Slot B did not auto-suspend after becoming idle")
	}

	// Re-Ensure Slot B -> MUST wake to Ready in < 1.5s with workspace file intact!
	wakeStart := time.Now()
	ensBWake, err := client.Ensure(ctx, southboundv1.EnsureRequest{
		InstanceID: "slot-b",
		Generation: 2,
		Mode:       southboundv1.ModeCloudHost,
		Network:    southboundv1.NetworkShared,
		Lease:      southboundv1.Lease{Epoch: 2, Holder: "pod-attack"},
	})
	wakeElapsed := time.Since(wakeStart)
	if err != nil {
		t.Fatalf("[A6] Wake Ensure slot-b failed: %v", err)
	}
	if ensBWake.State != southboundv1.SlotReady {
		t.Fatalf("[A6] Wake state = %s, want Ready", ensBWake.State)
	}
	if wakeElapsed >= 1500*time.Millisecond {
		t.Fatalf("[A6] Wake took %v (>= 1.5s)", wakeElapsed)
	}

	code, fileOut := proxyJSON("GET", "slot-b", "/api/workspace-file?name=persist.txt", nil)
	if code != 200 || fileOut["content"] != "SURVIVES_SUSPEND_AND_WAKE_2026" {
		t.Fatalf("[A6] workspace file not preserved across wake: status=%d resp=%+v", code, fileOut)
	}
	t.Logf("[A6] PASS: Zero false-kill while activeTerminals=1, auto-suspended when idle, woke in %v (< 1.5s) with workspace intact", wakeElapsed)

	// Cleanup Slot B cleanly.
	_ = client.Revoke(ctx, "slot-b", true)
}

func dialProxyWS(t *testing.T, baseURL, apiKey, sandboxID string) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", strings.TrimPrefix(baseURL, "http://"), 2*time.Second)
	if err != nil {
		t.Fatalf("dial proxy ws: %v", err)
	}
	_, err = fmt.Fprintf(conn,
		"GET /v1/slots/%s/proxy/ws HTTP/1.1\r\n"+
			"Host: localhost\r\n"+
			"Authorization: Bearer %s\r\n"+
			"Upgrade: websocket\r\n"+
			"Connection: Upgrade\r\n"+
			"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n"+
			"Sec-WebSocket-Version: 13\r\n\r\n", sandboxID, apiKey)
	if err != nil {
		t.Fatalf("write ws upgrade: %v", err)
	}
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "101") {
		t.Fatalf("expected 101 Switching Protocols for %s, got %q err=%v", sandboxID, statusLine, err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("read ws header: %v", err)
		}
		if line == "\r\n" {
			break
		}
	}
	return conn, br
}

func verifyWSEcho(t *testing.T, baseURL, apiKey, sandboxID, msg string) {
	t.Helper()
	conn, br := dialProxyWS(t, baseURL, apiKey, sandboxID)
	defer conn.Close()
	if _, err := conn.Write([]byte(msg)); err != nil {
		t.Fatalf("ws write %s: %v", sandboxID, err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, len(msg))
	if _, err := io.ReadFull(br, buf); err != nil {
		t.Fatalf("ws read %s: %v", sandboxID, err)
	}
	if string(buf) != msg {
		t.Fatalf("ws echo %s = %q, want %q", sandboxID, string(buf), msg)
	}
}
