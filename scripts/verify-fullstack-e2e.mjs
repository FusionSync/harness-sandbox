#!/usr/bin/env node
/**
 * Three-Layer Fullstack Cross-Language E2E Verification (Stage 4B).
 *
 * Connects all three real components in one automated end-to-end run:
 *   TypeScript `packages/harness-mesh/*` (harness-account + harness-devicenet + harness-gatekeeper + harness-headless-control)
 *     <-> Go `harness-control` (unified control center: pairing, Ed25519 mesh, embedded WS signaling, wake interceptor, scheduler, proxy)
 *     <-> Go `harness-supervisor` (multi-slot supervisor: .harness-lock.json fencing, fd3 secret delivery, UDS health/control, HTTP/WS proxy)
 *
 * Scenarios verified:
 *   1. Real `harness-supervisor` registers capacity with real `harness-control`.
 *   2. Registers a `suspended` `cloud_sandbox` intent while a desktop node running `harness-mesh`
 *      (`harness-account` + `harness-devicenet` ControlPlaneAdapter) completes pairing,
 *      Ed25519 challenge-signature registration, and WS signaling subscription.
 *   3. Click-to-Wake (< 1.5s SLA): desktop sends signaling `offer` to the `suspended` cloud_sandbox ->
 *      `harness-control` intercepts & invokes `harness-supervisor` -> slot boots via real
 *      `runtime/serve/bootstrap.mjs` (fd3 read & close) + `harness-gatekeeper` (0600 UDS) +
 *      `harness-headless-control` + `harness-devicenet` -> slot registers fresh bootId + Ready ->
 *      held signal is rebound & flushed -> slot replies `answer` to desktop over WS.
 *   4. Data-plane `/v1/sandboxes/{id}/proxy/*` HTTP (with Set-Cookie stripping) + RFC 6455 WebSocket
 *      bidirectional echo across control -> supervisor -> 0600 UDS -> gatekeeper -> slot DSH.
 *   5. Force revoke (< 2s) severs live WS with close code 1008 and reclaims slot capacity.
 */

import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { createHash, randomBytes } from 'node:crypto'
import fs from 'node:fs'
import http from 'node:http'
import net from 'node:net'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const REPO_ROOT = path.resolve(__dirname, '..')
const MESH_ROOT = path.join(REPO_ROOT, 'packages/harness-mesh')

function findBin(envKey, fallbackName) {
  const fromEnv = process.env[envKey]?.trim()
  if (fromEnv && fs.existsSync(fromEnv)) return fromEnv
  try {
    const resolved = execFileSync('which', [fallbackName], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).trim()
    if (resolved) return resolved
  } catch {
    // ignore
  }
  return null
}

function getFreePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer()
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address()
      const port = typeof addr === 'object' && addr ? addr.port : 0
      srv.close((err) => (err ? reject(err) : resolve(port)))
    })
    srv.on('error', reject)
  })
}

async function waitForHealth(url, label, getLogs, timeoutMs = 10_000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    try {
      const res = await fetch(url)
      if (res.ok) return
    } catch {
      // retry
    }
    await new Promise((r) => setTimeout(r, 80))
  }
  throw new Error(`${label} failed to become healthy at ${url}:\n${getLogs()}`)
}

async function waitUntil(cond, label, timeoutMs = 5_000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    if (cond()) return
    await new Promise((r) => setTimeout(r, 20))
  }
  throw new Error(`Timed out waiting for ${label}`)
}

function buildGoBinaries(outDir) {
  const goBin = findBin('GO_BIN', 'go')
  const controlBin = path.join(outDir, 'harness-control')
  const supervisorBin = path.join(outDir, 'harness-supervisor')

  if (goBin) {
    execFileSync(goBin, ['build', '-o', controlBin, './cmd/harness-control'], {
      cwd: REPO_ROOT,
      stdio: 'inherit',
      env: { ...process.env, CGO_ENABLED: '0' },
    })
    execFileSync(goBin, ['build', '-o', supervisorBin, './cmd/harness-supervisor'], {
      cwd: REPO_ROOT,
      stdio: 'inherit',
      env: { ...process.env, CGO_ENABLED: '0' },
    })
  } else {
    execFileSync(
      'docker',
      [
        'run', '--rm',
        '-v', `${REPO_ROOT}:/src:ro`,
        '-v', `${outDir}:/out`,
        '-w', '/src',
        '-e', 'CGO_ENABLED=0',
        'golang:1.23-alpine',
        'sh', '-c',
        'go build -o /out/harness-control ./cmd/harness-control && go build -o /out/harness-supervisor ./cmd/harness-supervisor',
      ],
      { stdio: 'inherit' },
    )
  }

  return { controlBin, supervisorBin }
}

/**
 * Writes a tiny launcher script used via HARNESS_BWRAP_BIN so real Go `harness-supervisor`
 * can spawn real Node.js slots with fd3 intact even on hosts/CI runners where unprivileged
 * user namespaces are restricted by AppArmor or bwrap is absent.
 */
function writeSlotLauncherShim(shimPath) {
  const content = `#!${process.execPath}
import { spawn } from 'node:child_process'

const args = process.argv.slice(2)
if (args.includes('--version')) {
  process.stdout.write('bubblewrap 0.9.0-e2e\\n')
  process.exit(0)
}

const sep = args.indexOf('--')
if (sep < 0 || sep + 1 >= args.length) {
  process.exit(0)
}
const cmd = args.slice(sep + 1)
if (cmd[0] === '/bin/true' || cmd[0] === 'true') {
  process.exit(0)
}
// Nested probe check: if inner command is this same shim running /bin/true, succeed immediately.
if (cmd[cmd.length - 1] === '/bin/true') {
  process.exit(0)
}

const childEnv = { ...process.env }
for (let i = 0; i < sep; i++) {
  if (args[i] === '--bind' && i + 2 < sep) {
    const src = args[i + 1]
    const dst = args[i + 2]
    if (dst === '/run/harness/slot') {
      childEnv.HARNESS_E2E_HOST_SLOT_RUN_DIR = src
    }
    if (dst === '/home/sandbox/.dsh') {
      childEnv.HARNESS_E2E_DSH_HOME = src
      const m = src.match(/\\/sandboxes\\/([^/]+)\\/dsh-home$/)
      if (m) childEnv.HARNESS_E2E_SANDBOX_ID = m[1]
    }
    i += 2
  } else if (args[i] === '--setenv' && i + 2 < sep) {
    childEnv[args[i + 1]] = args[i + 2]
    i += 2
  }
}

const child = spawn(cmd[0], cmd.slice(1), {
  env: childEnv,
  stdio: ['ignore', 'inherit', 'inherit', 3],
})

const forward = (sig) => {
  try { child.kill(sig) } catch {}
}
process.on('SIGTERM', () => forward('SIGTERM'))
process.on('SIGINT', () => forward('SIGINT'))

child.on('exit', (code, signal) => {
  if (signal) process.kill(process.pid, signal)
  process.exit(code ?? 0)
})
`
  fs.writeFileSync(shimPath, content, { mode: 0o755 })
}

/**
 * Writes the real in-slot DSH host script executed by `harness-supervisor` as:
 *   node --max-old-space-size=... --import runtime/serve/bootstrap.mjs slot-dsh-host.mjs web ...
 *
 * Inside the slot it loads the REAL compiled TypeScript `harness-mesh` packages:
 *   - `harness-shared` (reads fd3 secrets frozen by `runtime/serve/bootstrap.mjs`)
 *   - `harness-headless-control` (serves `/internal/control/{runtime-state,drain,auth,sessions/:id/bootstrap}`)
 *   - `harness-gatekeeper` (`GatekeeperCore` + `DirectHttpAdapter` on `0600` UDS `gatekeeper.sock`)
 *   - `harness-account` + `harness-devicenet` (completes Ed25519 challenge-register, WS signaling, Ready!)
 */
function writeSlotDshHost(hostScriptPath, meshBuildDir, slotConfigPath) {
  const sharedUrl = pathToFileURL(path.join(meshBuildDir, 'harness-shared/index.js')).href
  const accountUrl = pathToFileURL(path.join(meshBuildDir, 'harness-account/index.js')).href
  const devicenetUrl = pathToFileURL(path.join(meshBuildDir, 'harness-devicenet/index.js')).href
  const gatekeeperUrl = pathToFileURL(path.join(meshBuildDir, 'harness-gatekeeper/index.js')).href
  const headlessUrl = pathToFileURL(path.join(meshBuildDir, 'harness-headless-control/index.js')).href

  const content = `import fs from 'node:fs'
import http from 'node:http'
import path from 'node:path'

const shared = await import(${JSON.stringify(sharedUrl)})
const accountMod = await import(${JSON.stringify(accountUrl)})
const devicenetMod = await import(${JSON.stringify(devicenetUrl)})
const gatekeeperMod = await import(${JSON.stringify(gatekeeperUrl)})
const headlessMod = await import(${JSON.stringify(headlessUrl)})

// 1. Verify runtime/serve/bootstrap.mjs read & closed fd 3 and froze HARNESS_SECRETS_SYMBOL.
const secrets = globalThis[shared.HARNESS_SECRETS_SYMBOL]
if (!secrets || secrets.v !== 1 || !secrets.gatekeeperToken || !secrets.supervisorToken || !secrets.internalToken) {
  console.error('slot-dsh-host: missing fd3 secrets from bootstrap.mjs')
  process.exit(78)
}

let fd3Closed = false
try {
  const st = fs.fstatSync(3)
  // After bootstrap.mjs closes the fd 3 secret pipe, Node's ESM loader may reuse fd 3 for a regular file/socket.
  fd3Closed = !st.isFIFO()
} catch (err) {
  if (err && err.code === 'EBADF') fd3Closed = true
}

const sandboxId = process.env.HARNESS_E2E_SANDBOX_ID || 'unknown-sandbox'
const hostRunDir = process.env.HARNESS_E2E_HOST_SLOT_RUN_DIR
const sockPath = hostRunDir ? path.join(hostRunDir, 'gatekeeper.sock') : secrets.socket
const slotCfg = JSON.parse(fs.readFileSync(${JSON.stringify(slotConfigPath)}, 'utf8'))

// 2. Start local DSH loopback HTTP + RFC 6455 WS server with real harness-headless-control routes.
const registeredRoutes = []
const activeWs = new Set()
const localServer = http.createServer((req, res) => {
  const pathname = new URL(req.url ?? '/', 'http://127.0.0.1').pathname
  const exact = registeredRoutes.find((r) => r.kind === 'exact' && r.path === pathname)
  const prefix = registeredRoutes.find((r) => r.kind === 'prefix' && (pathname === r.path || pathname.startsWith(r.path + '/')))
  const route = exact ?? prefix
  if (route) {
    void route.handler(req, res)
    return
  }

  if (pathname === '/api/session/list') {
    res.writeHead(200, {
      'content-type': 'application/json',
      'set-cookie': 'dsh-auth-local=MUST_BE_STRIPPED_BY_GATEKEEPER',
    })
    res.end(JSON.stringify({
      ok: true,
      sandboxId,
      fd3Closed,
      sessions: [{ id: 'sess-e2e-1', cwd: '/home/sandbox/workspace' }],
    }))
    return
  }

  if (pathname === '/api/stream') {
    res.writeHead(200, { 'content-type': 'text/event-stream', 'cache-control': 'no-cache' })
    res.write('data: slot-chunk-1\\n\\n')
    res.write('data: slot-chunk-2\\n\\n')
    res.end('data: slot-chunk-3\\n\\n')
    return
  }

  res.writeHead(200, { 'content-type': 'application/json' })
  res.end(JSON.stringify({ ok: true, sandboxId, path: pathname }))
})

localServer.on('upgrade', (req, socket, head) => {
  const ws = gatekeeperMod.acceptWebSocketUpgrade(req, socket, head)
  if (!ws) return
  activeWs.add(ws)
  ws.on('message', (data, isBinary) => {
    ws.send(data, { binary: isBinary })
  })
  ws.on('close', () => activeWs.delete(ws))
})

await new Promise((r) => localServer.listen(0, '127.0.0.1', r))
const localPort = localServer.address().port
const localOrigin = 'http://127.0.0.1:' + localPort

// Minimal Cordis context wiring real harness-account + harness-headless-control.
const services = new Map([
  ['webServer', {
    host: '127.0.0.1',
    port: localPort,
    protocol: 'http:',
    getOrigin: () => localOrigin,
    register(route) {
      registeredRoutes.push(route)
      return () => {
        const idx = registeredRoutes.indexOf(route)
        if (idx >= 0) registeredRoutes.splice(idx, 1)
      }
    },
  }],
  ['agents', { get: () => undefined, list: () => [] }],
  ['terminalController', { owners: new Map(), list: () => [] }],
])
const listeners = new Map()
const ctx = {
  logger: { info: () => {}, warn: () => {}, error: () => {}, debug: () => {} },
  get: (name) => services.get(name),
  provide(name, svc) {
    services.set(name, svc)
    ctx[name] = svc
    return () => { services.delete(name); delete ctx[name] }
  },
  on(ev, fn) {
    let set = listeners.get(ev)
    if (!set) { set = new Set(); listeners.set(ev, set) }
    set.add(fn)
    return () => set.delete(fn)
  },
  emit(ev, ...args) {
    const set = listeners.get(ev)
    if (set) for (const fn of [...set]) fn(...args)
  },
}
for (const [k, v] of services) ctx[k] = v

const disposeAccount = accountMod.apply(ctx, {
  controlPlaneUrl: slotCfg.controlPlaneUrl,
  accessToken: slotCfg.accessToken,
  principal: slotCfg.principal,
})
const disposeHeadless = headlessMod.apply(ctx, {
  internalToken: secrets.internalToken,
})

// 3. Start real harness-gatekeeper UDS DirectHttpAdapter (0600 permissions) using fd3 tokens.
const gkCore = new gatekeeperMod.GatekeeperCore({
  localDshBaseUrl: localOrigin,
  localDshCookie: 'dsh-auth-local=ok',
  socketPath: sockPath,
})
const udsAdapter = new gatekeeperMod.DirectHttpAdapter(gkCore, { socketPath: sockPath })
await udsAdapter.start()

// 4. Start real harness-devicenet node inside the woken slot:
//    Ed25519 challenge-register -> WS signaling -> Ready -> reply to flushed wake offers!
const stateDir = path.join(process.env.HARNESS_E2E_DSH_HOME || path.dirname(sockPath), 'mesh-state')
fs.mkdirSync(stateDir, { recursive: true })
const slotMesh = new devicenetMod.HarnessDeviceNetService({
  account: ctx.meshAccount,
  pathPrefix: '/v1/mesh',
  stateDir,
  terminalId: sandboxId,
  kind: 'cloud_sandbox',
  hostname: sandboxId + '.sandbox.local',
  displayName: 'Cloud Sandbox ' + sandboxId,
})

slotMesh.onSignal((env) => {
  const fromNode = typeof env.from === 'string' ? env.from : (env.from?.nodeId ?? env.from_terminal_id)
  if (env.kind === 'offer' && fromNode) {
    void slotMesh.sendSignal(fromNode, 'answer', {
      sdp: 'v=0 woken-sandbox-answer',
      sandboxId,
      receivedOfferSdp: env.payload?.sdp ?? null,
      targetBootId: env.targetBootId ?? null,
      fd3Closed,
    }).catch((err) => {
      console.error('slot-dsh-host: failed to send answer:', err)
    })
  }
})

await slotMesh.start()

const shutdown = async () => {
  try { await slotMesh.stop() } catch {}
  try { await udsAdapter.stop() } catch {}
  try { disposeHeadless() } catch {}
  try { disposeAccount() } catch {}
  for (const ws of activeWs) ws.terminate()
  localServer.close(() => process.exit(0))
  setTimeout(() => process.exit(0), 300).unref()
}

process.on('SIGTERM', () => { void shutdown() })
process.on('SIGINT', () => { void shutdown() })
`
  fs.writeFileSync(hostScriptPath, content, { mode: 0o755 })
}

/**
 * Minimal RFC 6455 WebSocket client over raw TCP so we can verify both bidirectional
 * data-plane echo AND exact close frame code 1008 on force revoke!
 */
function openRawWebSocket(urlStr, headers = {}) {
  return new Promise((resolve, reject) => {
    const u = new URL(urlStr)
    const sock = net.createConnection({ host: u.hostname, port: Number(u.port) })
    const wsKey = randomBytes(16).toString('base64')
    const expectedAccept = createHash('sha1')
      .update(wsKey + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11')
      .digest('base64')

    let handshakeDone = false
    let buf = Buffer.alloc(0)
    const frames = []
    const waiters = []

    const pushFrame = (frame) => {
      if (waiters.length > 0) {
        const w = waiters.shift()
        w.resolve(frame)
      } else {
        frames.push(frame)
      }
    }

    const parseFrames = () => {
      while (buf.length >= 2) {
        const opcode = buf[0] & 0x0f
        const masked = (buf[1] & 0x80) !== 0
        let len = buf[1] & 0x7f
        let offset = 2
        if (len === 126) {
          if (buf.length < 4) return
          len = buf.readUInt16BE(2)
          offset = 4
        } else if (len === 127) {
          if (buf.length < 10) return
          len = Number(buf.readBigUInt64BE(2))
          offset = 10
        }
        const maskLen = masked ? 4 : 0
        if (buf.length < offset + maskLen + len) return
        const payload = Buffer.from(buf.subarray(offset + maskLen, offset + maskLen + len))
        if (masked) {
          const mask = buf.subarray(offset, offset + 4)
          for (let i = 0; i < payload.length; i++) payload[i] ^= mask[i & 3]
        }
        buf = buf.subarray(offset + maskLen + len)
        pushFrame({ opcode, payload })
      }
    }

    sock.on('connect', () => {
      const extraLines = Object.entries(headers)
        .map(([k, v]) => `${k}: ${v}\r\n`)
        .join('')
      sock.write(
        `GET ${u.pathname}${u.search} HTTP/1.1\r\n` +
        `Host: ${u.host}\r\n` +
        `Upgrade: websocket\r\n` +
        `Connection: Upgrade\r\n` +
        `Sec-WebSocket-Key: ${wsKey}\r\n` +
        `Sec-WebSocket-Version: 13\r\n` +
        extraLines +
        `\r\n`,
      )
    })

    sock.on('data', (chunk) => {
      buf = Buffer.concat([buf, chunk])
      if (!handshakeDone) {
        const idx = buf.indexOf('\r\n\r\n')
        if (idx < 0) return
        const headStr = buf.subarray(0, idx).toString('utf8')
        buf = buf.subarray(idx + 4)
        if (!headStr.startsWith('HTTP/1.1 101') || !headStr.toLowerCase().includes(`sec-websocket-accept: ${expectedAccept.toLowerCase()}`)) {
          sock.destroy()
          reject(new Error(`WebSocket handshake failed:\n${headStr}`))
          return
        }
        handshakeDone = true
        resolve({
          sendText(text) {
            const payload = Buffer.from(text, 'utf8')
            const mask = randomBytes(4)
            const header = payload.length < 126
              ? Buffer.from([0x81, 0x80 | payload.length])
              : Buffer.from([0x81, 0x80 | 126, (payload.length >> 8) & 0xff, payload.length & 0xff])
            const masked = Buffer.allocUnsafe(payload.length)
            for (let i = 0; i < payload.length; i++) masked[i] = payload[i] ^ mask[i & 3]
            sock.write(Buffer.concat([header, mask, masked]))
          },
          nextFrame(timeoutMs = 5_000) {
            if (frames.length > 0) return Promise.resolve(frames.shift())
            return new Promise((res, rej) => {
              const timer = setTimeout(() => {
                const i = waiters.indexOf(entry)
                if (i >= 0) waiters.splice(i, 1)
                rej(new Error('Timed out waiting for WebSocket frame'))
              }, timeoutMs)
              const entry = {
                resolve: (f) => { clearTimeout(timer); res(f) },
                reject: (e) => { clearTimeout(timer); rej(e) },
              }
              waiters.push(entry)
            })
          },
          close() {
            try { sock.destroy() } catch {}
          },
        })
      }
      parseFrames()
    })

    sock.on('error', (err) => {
      if (!handshakeDone) reject(err)
      else while (waiters.length) waiters.shift().reject(err)
    })
    sock.on('close', () => {
      while (waiters.length) waiters.shift().reject(new Error('WebSocket closed'))
    })
  })
}

async function main() {
  // Keep tmpDir short so Unix domain socket paths stay well below Linux's 108-byte sun_path limit.
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'hse2e-'))
  const binDir = path.join(tmpDir, 'bin')
  const meshBuildDir = path.join(tmpDir, 'mesh-dist')
  const storageRoot = path.join(tmpDir, 'storage')
  const runDir = path.join(tmpDir, 'run')
  fs.mkdirSync(binDir, { recursive: true })
  fs.mkdirSync(storageRoot, { recursive: true })
  fs.mkdirSync(runDir, { recursive: true })

  let controlProc = null
  let supervisorProc = null
  let controlLogs = ''
  let supervisorLogs = ''
  const cleanups = []

  try {
    console.log('=== [E2E Step 0] Building Go harness-control, Go harness-supervisor & TS harness-mesh ===')
    const { controlBin, supervisorBin } = buildGoBinaries(binDir)
    execFileSync(
      process.execPath,
      [path.join(MESH_ROOT, 'scripts/build-and-typecheck.mjs'), '--emit-dir', meshBuildDir, '--skip-tsc'],
      { stdio: 'inherit', env: process.env },
    )

    const accountMod = await import(pathToFileURL(path.join(meshBuildDir, 'harness-account/index.js')).href)
    const devicenetMod = await import(pathToFileURL(path.join(meshBuildDir, 'harness-devicenet/index.js')).href)

    const controlPort = await getFreePort()
    const supervisorPort = await getFreePort()
    const controlUrl = `http://127.0.0.1:${controlPort}`
    const supervisorUrl = `http://127.0.0.1:${supervisorPort}`

    const svcApiKey = `hk_svc_${randomBytes(16).toString('hex')}`
    const aliceApiKey = `hk_alice_${randomBytes(16).toString('hex')}`
    const supApiKey = `hs_sup_${randomBytes(16).toString('hex')}`

    const apiKeysFile = path.join(tmpDir, 'control-api-keys.txt')
    const supKeyFile = path.join(tmpDir, 'supervisor-api-key.txt')
    const turnSecretFile = path.join(tmpDir, 'turn-secret.txt')
    fs.writeFileSync(
      apiKeysFile,
      `${svcApiKey}=tenant-e2e:svc-admin:service,admin\n${aliceApiKey}=tenant-e2e:user-alice:user,node\n`,
      { mode: 0o600 },
    )
    fs.writeFileSync(supKeyFile, `${supApiKey}\n`, { mode: 0o600 })
    fs.writeFileSync(turnSecretFile, 'e2e-coturn-secret\n', { mode: 0o600 })

    // Prepare slot runtime shim + real harness-mesh slot host script.
    const slotLauncherPath = path.join(tmpDir, 'e2e-slot-launcher.mjs')
    const slotHostPath = path.join(tmpDir, 'slot-dsh-host.mjs')
    const slotConfigPath = path.join(tmpDir, 'slot-config.json')
    writeSlotLauncherShim(slotLauncherPath)
    writeSlotDshHost(slotHostPath, meshBuildDir, slotConfigPath)
    fs.writeFileSync(slotConfigPath, JSON.stringify({
      controlPlaneUrl: controlUrl,
      accessToken: aliceApiKey,
      principal: { tenantId: 'tenant-e2e', userId: 'user-alice', displayName: 'Alice Cloud Sandbox' },
    }), { mode: 0o600 })

    // ───────────────────────────────────────────────────────────────────────────
    // Step 1: Start real Go harness-control & Go harness-supervisor, register capacity
    // ───────────────────────────────────────────────────────────────────────────
    console.log('\n=== [E2E Step 1] Starting Go harness-control & Go harness-supervisor and registering capacity ===')
    controlProc = spawn(controlBin, [], {
      env: {
        ...process.env,
        HARNESS_CONTROL_LISTEN_ADDR: `127.0.0.1:${controlPort}`,
        HARNESS_CONTROL_PUBLIC_BASE_URL: controlUrl,
        HARNESS_CONTROL_AUTH_KIND: 'builtin',
        HARNESS_CONTROL_AUTH_API_KEYS_FILE: apiKeysFile,
        HARNESS_CONTROL_SUPERVISOR_TOKEN_FILE: supKeyFile,
        HARNESS_CONTROL_TURN_URLS: 'turn:turn.example.com:3478?transport=udp',
        HARNESS_CONTROL_TURN_SECRET_FILE: turnSecretFile,
        HARNESS_CONTROL_COMPAT_PREFIXES: '/client',
      },
      stdio: ['ignore', 'pipe', 'pipe'],
    })
    controlProc.stdout.on('data', (d) => { controlLogs += d.toString('utf8') })
    controlProc.stderr.on('data', (d) => { controlLogs += d.toString('utf8') })

    supervisorProc = spawn(supervisorBin, [], {
      env: {
        ...process.env,
        HARNESS_SUPERVISOR_LISTEN: `127.0.0.1:${supervisorPort}`,
        HARNESS_SUPERVISOR_API_AUTH: 'bearer',
        HARNESS_SUPERVISOR_API_KEY_FILE: supKeyFile,
        HARNESS_SLOTS_MAX: '4',
        HARNESS_STORAGE_ROOT: storageRoot,
        HARNESS_RUN_DIR: runDir,
        HARNESS_MODE: 'cloud_host',
        HARNESS_BWRAP_BIN: slotLauncherPath,
        HARNESS_NODE_BIN: process.execPath,
        HARNESS_BOOTSTRAP_PATH: path.join(REPO_ROOT, 'runtime/serve/bootstrap.mjs'),
        HARNESS_DSH_ENTRY: slotHostPath,
        HARNESS_BASE_PATCH: '',
        HARNESS_START_READY_TIMEOUT: '5s',
        HARNESS_REVOKE_DEADLINE: '2s',
      },
      stdio: ['ignore', 'pipe', 'pipe'],
    })
    supervisorProc.stdout.on('data', (d) => { supervisorLogs += d.toString('utf8') })
    supervisorProc.stderr.on('data', (d) => { supervisorLogs += d.toString('utf8') })

    await waitForHealth(`${controlUrl}/healthz`, 'harness-control', () => controlLogs)
    await waitForHealth(`${supervisorUrl}/healthz`, 'harness-supervisor', () => supervisorLogs)
    await waitForHealth(`${supervisorUrl}/readyz`, 'harness-supervisor /readyz', () => supervisorLogs)

    // Register supervisor pod with control plane.
    const regSupRes = await fetch(`${controlUrl}/v1/supervisors/register`, {
      method: 'POST',
      headers: {
        authorization: `Bearer ${svcApiKey}`,
        'content-type': 'application/json',
      },
      body: JSON.stringify({
        pod: 'sup-e2e-1',
        baseUrl: supervisorUrl,
        backend: 'shared',
      }),
    })
    assert.equal(regSupRes.status, 200, `register supervisor failed: ${await regSupRes.text()}`)

    const scalerRes = await fetch(`${controlUrl}/v1/scaler/metrics`)
    assert.equal(scalerRes.status, 200)
    const scalerMetrics = await scalerRes.json()
    assert.equal(scalerMetrics.slotsTotal, 4, `expected 4 total slots, got ${JSON.stringify(scalerMetrics)}`)
    assert.equal(scalerMetrics.slotsWarm, 4)
    console.log('[E2E Step 1] PASS: harness-supervisor registered on harness-control (4 warm slots ready)')

    // ───────────────────────────────────────────────────────────────────────────
    // Step 2: Register suspended cloud_sandbox intent + pair & start TS harness-mesh desktop
    // ───────────────────────────────────────────────────────────────────────────
    console.log('\n=== [E2E Step 2] Creating suspended cloud_sandbox intent & starting TS harness-mesh desktop node ===')
    const sandboxId = 'sb-e2e-cloud-1'
    const intentRes = await fetch(`${controlUrl}/v1/intents`, {
      method: 'POST',
      headers: {
        authorization: `Bearer ${aliceApiKey}`,
        'content-type': 'application/json',
      },
      body: JSON.stringify({
        sandboxId,
        owner: { tenantId: 'tenant-e2e', userId: 'user-alice' },
        mode: 'cloud_host',
        desired: 'Active',
        pool: 'shared',
      }),
    })
    assert.equal(intentRes.status, 200, `upsert intent failed: ${await intentRes.text()}`)

    // Pair desktop node via real harness-account device pairing (/v1/pair/start -> /v1/pair/exchange)!
    const aliceSeedAccount = new accountMod.HarnessAccountService(undefined, {
      controlPlaneUrl: controlUrl,
      accessToken: aliceApiKey,
      principal: { tenantId: 'tenant-e2e', userId: 'user-alice', displayName: 'Alice Seed' },
    })
    const pairCode = await aliceSeedAccount.startPairing(300)
    assert.ok(pairCode.code && pairCode.code.includes('-'), 'expected valid pairing code')

    const desktopAccount = new accountMod.HarnessAccountService()
    const pairedSnap = await desktopAccount.pairWithCode({
      controlPlaneUrl: controlUrl,
      code: pairCode.code,
      nodeId: 'desktop-alice-e2e',
    })
    assert.equal(pairedSnap.signedIn, true)
    assert.equal(pairedSnap.principal?.userId, 'user-alice')
    const desktopBearer = await desktopAccount.getAccessToken()
    assert.ok(desktopBearer)

    // Start real HarnessDeviceNetService desktop node (Ed25519 challenge-register + WS signaling).
    const desktopNode = new devicenetMod.HarnessDeviceNetService({
      account: desktopAccount,
      pathPrefix: '/v1/mesh',
      stateDir: path.join(tmpDir, 'desktop-state'),
      terminalId: 'desktop-alice-e2e',
      kind: 'desktop',
      hostname: 'alice-workstation.local',
      displayName: 'Alice Workstation',
    })
    cleanups.push(() => desktopNode.stop())

    const receivedOnDesktop = []
    desktopNode.onSignal((env) => receivedOnDesktop.push(env))
    await desktopNode.start()

    // Verify desktop sees the suspended cloud_sandbox in device directory.
    const dirBefore = await desktopNode.refreshDirectory()
    const sbBefore = dirBefore.devices.find((d) => d.terminalId === sandboxId)
    assert.ok(sbBefore, `cloud_sandbox ${sandboxId} must appear in desktop device directory`)
    assert.equal(sbBefore.kind, 'cloud_sandbox')
    assert.equal(sbBefore.presence, 'suspended')
    assert.equal(sbBefore.online, false)
    console.log('[E2E Step 2] PASS: suspended cloud_sandbox registered & TS desktop paired/registered/subscribed')

    // ───────────────────────────────────────────────────────────────────────────
    // Step 3: Click-to-Wake (< 1.5s) signaling interception -> slot boot -> flush -> answer
    // ───────────────────────────────────────────────────────────────────────────
    console.log('\n=== [E2E Step 3] Triggering Click-to-Wake signaling (< 1.5s SLA) from TS desktop to suspended sandbox ===')
    const wakeStartMs = performance.now()
    const sigRes = await desktopNode.sendSignal(sandboxId, 'offer', {
      sdp: 'v=0 fullstack-click-to-wake-offer',
    })
    assert.equal(sigRes.ok, true, `sendSignal failed: ${JSON.stringify(sigRes)}`)
    assert.equal(sigRes.waking, true, 'first signal to suspended sandbox must be intercepted with waking=true')

    const senderOf = (e) => (typeof e.from === 'string' ? e.from : (e.from?.nodeId ?? e.from_terminal_id))
    await waitUntil(
      () => receivedOnDesktop.some((e) => e.kind === 'answer' && senderOf(e) === sandboxId),
      'woken sandbox answer signal over WS',
      4_000,
    )
    const wakeElapsedMs = Math.round(performance.now() - wakeStartMs)
    const answerEnv = receivedOnDesktop.find((e) => e.kind === 'answer' && senderOf(e) === sandboxId)
    assert.equal(answerEnv.payload.sdp, 'v=0 woken-sandbox-answer')
    assert.equal(answerEnv.payload.receivedOfferSdp, 'v=0 fullstack-click-to-wake-offer')
    assert.ok(answerEnv.payload.targetBootId, 'flushed offer must carry rebound targetBootId')
    assert.equal(answerEnv.payload.fd3Closed, true, 'bootstrap.mjs must have closed fd 3 inside slot')
    assert.ok(
      wakeElapsedMs < 1500,
      `Click-to-Wake end-to-end latency ${wakeElapsedMs}ms exceeded 1500ms SLA`,
    )

    // Verify sandbox is now Ready on supervisor with fencing leaseEpoch=1 and online in mesh directory.
    const supCapRes = await fetch(`${supervisorUrl}/v1/capacity`, {
      headers: { authorization: `Bearer ${supApiKey}` },
    })
    assert.equal(supCapRes.status, 200)
    const supCap = await supCapRes.json()
    assert.equal(supCap.slotsUsed, 1, `expected slotsUsed=1, got ${JSON.stringify(supCap)}`)
    assert.equal(supCap.slotsWarm, 3)

    const sbStatusRes = await fetch(`${supervisorUrl}/v1/sandboxes/${sandboxId}`, {
      headers: { authorization: `Bearer ${supApiKey}` },
    })
    assert.equal(sbStatusRes.status, 200)
    const sbStatus = await sbStatusRes.json()
    assert.equal(sbStatus.state, 'Ready')
    assert.equal(sbStatus.leaseEpoch, 1)

    const dirAfter = await desktopNode.refreshDirectory()
    const sbAfter = dirAfter.devices.find((d) => d.terminalId === sandboxId)
    assert.equal(sbAfter?.presence, 'online', 'woken cloud_sandbox must transition to online')
    console.log(`[E2E Step 3] PASS: Click-to-Wake + slot boot + signal flush + WS answer completed in ${wakeElapsedMs}ms (< 1500ms)!`)

    // ───────────────────────────────────────────────────────────────────────────
    // Step 4: Data-plane /v1/sandboxes/{id}/proxy/* HTTP + SSE + RFC 6455 WS echo
    // ───────────────────────────────────────────────────────────────────────────
    console.log('\n=== [E2E Step 4] Verifying full-chain data-plane proxy (HTTP + SSE + WebSocket) ===')
    const proxyHttpRes = await fetch(`${controlUrl}/v1/sandboxes/${sandboxId}/proxy/api/session/list`, {
      method: 'POST',
      headers: {
        authorization: `Bearer ${desktopBearer}`,
        'content-type': 'application/json',
      },
      body: JSON.stringify({}),
    })
    assert.equal(proxyHttpRes.status, 200, `proxy HTTP failed: ${proxyHttpRes.status}`)
    assert.equal(proxyHttpRes.headers.get('set-cookie'), null, 'Gatekeeper must strip Set-Cookie across proxy chain')
    const proxyHttpJson = await proxyHttpRes.json()
    assert.equal(proxyHttpJson.ok, true)
    assert.equal(proxyHttpJson.sandboxId, sandboxId)
    assert.equal(proxyHttpJson.fd3Closed, true)

    // Data-plane WebSocket Upgrade + bidirectional echo through control -> supervisor -> UDS -> gatekeeper -> DSH.
    const proxyWs = await openRawWebSocket(
      `ws://127.0.0.1:${controlPort}/v1/sandboxes/${sandboxId}/proxy/api/remote.mux`,
      { Authorization: `Bearer ${desktopBearer}` },
    )
    cleanups.push(() => proxyWs.close())

    const wsPayload = 'FULLSTACK_E2E_WS_ROUNDTRIP_OK'
    proxyWs.sendText(wsPayload)
    const echoedFrame = await proxyWs.nextFrame(3_000)
    assert.equal(echoedFrame.opcode, 0x01, 'expected text WS frame')
    assert.equal(echoedFrame.payload.toString('utf8'), wsPayload)
    console.log('[E2E Step 4] PASS: data-plane HTTP + Set-Cookie stripping + WebSocket echo verified across all 3 layers!')

    // ───────────────────────────────────────────────────────────────────────────
    // Step 5: Force Revoke (< 2s) severs live WS with close code 1008 & frees slot
    // ───────────────────────────────────────────────────────────────────────────
    console.log('\n=== [E2E Step 5] Verifying < 2s force Revoke severs live proxy WS (1008) & frees slot ===')
    const revStart = performance.now()
    const revRes = await fetch(`${controlUrl}/v1/sandboxes/${sandboxId}/revoke`, {
      method: 'POST',
      headers: { authorization: `Bearer ${desktopBearer}` },
    })
    assert.equal(revRes.status, 200, `revoke failed: ${await revRes.text()}`)
    const revElapsedMs = Math.round(performance.now() - revStart)
    assert.ok(revElapsedMs < 2000, `Revoke took ${revElapsedMs}ms (>= 2000ms)`)

    const closeFrame = await proxyWs.nextFrame(2_000)
    assert.equal(closeFrame.opcode, 0x08, 'expected WS Close frame on revoke')
    assert.equal(closeFrame.payload.readUInt16BE(0), 1008, 'expected WS close status 1008 (Policy Violation)')

    const capAfterRevoke = await (await fetch(`${supervisorUrl}/v1/capacity`, {
      headers: { authorization: `Bearer ${supApiKey}` },
    })).json()
    assert.equal(capAfterRevoke.slotsUsed, 0, 'slot capacity must be reclaimed after revoke')
    assert.equal(capAfterRevoke.slotsWarm, 4)
    console.log(`[E2E Step 5] PASS: force Revoke completed in ${revElapsedMs}ms, WS received 1008, slot reclaimed!`)

    console.log('\nALL THREE-LAYER FULLSTACK E2E VERIFICATION GATES PASSED 100%!')
  } catch (err) {
    if (controlLogs) console.error('\n--- harness-control logs ---\n' + controlLogs)
    if (supervisorLogs) console.error('\n--- harness-supervisor logs ---\n' + supervisorLogs)
    throw err
  } finally {
    for (const fn of cleanups.reverse()) {
      try { await fn() } catch {}
    }
    for (const proc of [supervisorProc, controlProc]) {
      if (proc && !proc.killed) {
        try { proc.kill('SIGTERM') } catch {}
      }
    }
    await new Promise((r) => setTimeout(r, 200))
    for (const proc of [supervisorProc, controlProc]) {
      if (proc && proc.exitCode === null) {
        try { proc.kill('SIGKILL') } catch {}
      }
    }
    fs.rmSync(tmpDir, { recursive: true, force: true })
  }
}

main().catch((err) => {
  console.error('\nTHREE-LAYER FULLSTACK E2E FAILED:', err)
  process.exit(1)
})
