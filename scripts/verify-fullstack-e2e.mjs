#!/usr/bin/env node
/**
 * Three-Layer Fullstack Cross-Language E2E Verification (v2 Clean 6-Table Architecture).
 *
 * Connects all three real components in one automated end-to-end run:
 *   TypeScript `packages/dsh-mesh/*` (fusion-account + fusion-devicenet + fusion-gatekeeper + fusion-headless-control)
 *     <-> Go `fusion-control` v2 (Gin + GORM + goose/v3 + gorilla/websocket + Policy Engine + WakeHook)
 *     <-> Go `fusion-supervisor` (multi-slot supervisor: .fusion-lock.json fencing, fd3 secret delivery, 0600 UDS, HTTP/WS proxy)
 *
 * Scenarios verified:
 *   1. Standalone admin initialization (`POST /v1/auth/setup`, second setup locked 409) & supervisor host registration (`POST /v1/hosts/register`).
 *   2. Create `sandbox_slot` instance (`POST /v1/instances`), start once so in-slot `fusion-devicenet` registers with `instance_id`
 *      (verifying automatic zero-FK `instances.node_id` backfill), then suspend (`POST /v1/instances/:id/suspend`).
 *   3. Pair a TS desktop node (`/v1/pair/start` -> `/v1/pair/exchange`), register via Ed25519 challenge-proof, and trigger
 *      Click-to-Wake (< 1.5s SLA): desktop signals suspended instance node -> WakeHook holds offer & boots slot ->
 *      slot boots via `runtime/serve/bootstrap.mjs` (fd3 read & close) + `fusion-gatekeeper` (0600 UDS) + `fusion-devicenet` ->
 *      slot sends `/ready` -> held offer rebound & flushed -> slot replies `answer` over gorilla/websocket!
 *   4. Data-plane `/v1/instances/:id/proxy/*` HTTP (with Set-Cookie stripping) + RFC 6455 WebSocket bidirectional echo.
 *   5. `DELETE /v1/instances/:id` (< 2s) severs live WS with close code 1008, reclaims slot capacity,
 *      AND archives the associated node (`status === "archived"`, NEVER hard-deleted)!
 */

import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { createHash, randomBytes } from 'node:crypto'
import fs from 'node:fs'
import net from 'node:net'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const REPO_ROOT = path.resolve(__dirname, '..')
const CONTROL_ROOT = path.resolve(process.env.FUSION_CONTROL_DIR || path.join(REPO_ROOT, '..', 'fusion-control'))
const MESH_ROOT = path.resolve(process.env.FUSION_MESH_DIR || path.join(REPO_ROOT, '..', 'dsh-harness-mesh'))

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
    if (await cond()) return
    await new Promise((r) => setTimeout(r, 25))
  }
  throw new Error(`Timed out waiting for ${label}`)
}

function buildGoBinaries(outDir) {
  const goBin = findBin('GO_BIN', 'go')
  const controlBin = path.join(outDir, 'fusion-control')
  const supervisorBin = path.join(outDir, 'fusion-supervisor')

  if (goBin) {
    execFileSync(goBin, ['build', '-o', controlBin, './cmd/fusion-control'], {
      cwd: CONTROL_ROOT,
      stdio: 'inherit',
      env: { ...process.env, CGO_ENABLED: '0', GOTOOLCHAIN: 'local' },
    })
    execFileSync(goBin, ['build', '-o', supervisorBin, './cmd/fusion-supervisor'], {
      cwd: REPO_ROOT,
      stdio: 'inherit',
      env: { ...process.env, CGO_ENABLED: '0', GOTOOLCHAIN: 'local' },
    })
  } else {
    throw new Error('GO_BIN / go not found in PATH')
  }

  return { controlBin, supervisorBin }
}

function writeSlotLauncherShim(shimPath) {
  const content = `#!${process.execPath}
import fs from 'node:fs'
import { spawn } from 'node:child_process'

const args = process.argv.slice(2)
if (args.includes('--version')) {
  process.stdout.write('bubblewrap 0.9.0-e2e\\n')
  process.exit(0)
}

const sep = args.indexOf('--')
if (sep < 0 || sep + 1 >= args.length) process.exit(0)
const cmd = args.slice(sep + 1)
if (cmd[0] === '/bin/true' || cmd[0] === 'true' || cmd[cmd.length - 1] === '/bin/true') {
  process.exit(0)
}

const childEnv = { ...process.env }
let hostWorkspaceDir = ''
for (let i = 0; i < sep; i++) {
  if (args[i] === '--bind' && i + 2 < sep) {
    const src = args[i + 1]
    const dst = args[i + 2]
    if (dst === '/run/fusion/slot') childEnv.FUSION_E2E_HOST_SLOT_RUN_DIR = src
    if (dst === '/home/sandbox/workspace') hostWorkspaceDir = src
    if (dst === '/home/sandbox/.dsh') {
      childEnv.FUSION_E2E_DSH_HOME = src
      const m = src.match(/\\/(?:instances|sandboxes)\\/([^/]+)\\/(?:app-home|dsh-home)$/)
      if (m) childEnv.FUSION_E2E_SANDBOX_ID = m[1]
    }
    i += 2
  } else if (args[i] === '--setenv' && i + 2 < sep) {
    childEnv[args[i + 1]] = args[i + 2]
    i += 2
  }
}
if (hostWorkspaceDir && childEnv.STATIC_ROOT === '/home/sandbox/workspace') {
  childEnv.STATIC_ROOT = hostWorkspaceDir
}

const hasFd3 = (() => {
  try {
    fs.fstatSync(3)
    return true
  } catch {
    return false
  }
})()

const child = spawn(cmd[0], cmd.slice(1), {
  env: childEnv,
  stdio: hasFd3 ? ['ignore', 'inherit', 'inherit', 3] : ['ignore', 'inherit', 'inherit'],
})

const forward = (sig) => { try { child.kill(sig) } catch {} }
process.on('SIGTERM', () => forward('SIGTERM'))
process.on('SIGINT', () => forward('SIGINT'))

child.on('exit', (code, signal) => {
  if (signal) process.kill(process.pid, signal)
  process.exit(code ?? 0)
})
`
  fs.writeFileSync(shimPath, content, { mode: 0o755 })
}

function writeSlotDshHost(hostScriptPath, meshBuildDir, slotConfigPath) {
  const sharedUrl = pathToFileURL(path.join(meshBuildDir, 'shared/index.js')).href
  const accountUrl = pathToFileURL(path.join(meshBuildDir, 'account/index.js')).href
  const devicenetUrl = pathToFileURL(path.join(meshBuildDir, 'devicenet/index.js')).href
  const gatekeeperUrl = pathToFileURL(path.join(meshBuildDir, 'gatekeeper/index.js')).href
  const headlessUrl = pathToFileURL(path.join(meshBuildDir, 'headless-control/index.js')).href

  const content = `import fs from 'node:fs'
import http from 'node:http'
import path from 'node:path'

const shared = await import(${JSON.stringify(sharedUrl)})
const accountMod = await import(${JSON.stringify(accountUrl)})
const devicenetMod = await import(${JSON.stringify(devicenetUrl)})
const gatekeeperMod = await import(${JSON.stringify(gatekeeperUrl)})
const headlessMod = await import(${JSON.stringify(headlessUrl)})

const secrets = globalThis[shared.FUSION_SECRETS_SYMBOL ?? Symbol.for('fusion.secrets')]
if (!secrets || secrets.v !== 1 || !secrets.gatekeeperToken || !secrets.supervisorToken || !secrets.internalToken) {
  console.error('slot-dsh-host: missing fd3 secrets from bootstrap.mjs')
  process.exit(78)
}

let fd3Closed = false
try {
  const st = fs.fstatSync(3)
  fd3Closed = !st.isFIFO()
} catch (err) {
  if (err && err.code === 'EBADF') fd3Closed = true
}

const instanceId = process.env.FUSION_E2E_SANDBOX_ID || 'unknown-instance'
const hostRunDir = process.env.FUSION_E2E_HOST_SLOT_RUN_DIR
const sockPath = hostRunDir ? path.join(hostRunDir, 'gatekeeper.sock') : secrets.socket
const slotCfg = JSON.parse(fs.readFileSync(${JSON.stringify(slotConfigPath)}, 'utf8'))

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
      instanceId,
      fd3Closed,
      sessions: [{ id: 'sess-e2e-1', cwd: '/home/sandbox/workspace' }],
    }))
    return
  }

  res.writeHead(200, { 'content-type': 'application/json' })
  res.end(JSON.stringify({ ok: true, instanceId, path: pathname }))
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

const gkCore = new gatekeeperMod.GatekeeperCore({
  localDshBaseUrl: localOrigin,
  localDshCookie: 'dsh-auth-local=ok',
  socketPath: sockPath,
})
const udsAdapter = new gatekeeperMod.DirectHttpAdapter(gkCore, { socketPath: sockPath })
await udsAdapter.start()

const stateDir = path.join(process.env.FUSION_E2E_DSH_HOME || path.dirname(sockPath), 'mesh-state')
fs.mkdirSync(stateDir, { recursive: true })
const slotMesh = new devicenetMod.FusionDeviceNetService({
  account: ctx.meshAccount,
  pathPrefix: '/v1/mesh',
  stateDir,
  terminalId: instanceId,
  instanceId,
  kind: 'cloud_sandbox',
  hostname: instanceId + '.sandbox.local',
  displayName: 'Cloud Instance ' + instanceId,
})

slotMesh.onSignal((env) => {
  const fromNode = typeof env.from === 'string' ? env.from : (env.from?.nodeId ?? env.from_terminal_id)
  if (env.kind === 'offer' && fromNode) {
    void slotMesh.sendSignal(fromNode, 'answer', {
      sdp: 'v=0 woken-instance-answer',
      instanceId,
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
      if (waiters.length > 0) waiters.shift().resolve(frame)
      else frames.push(frame)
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
          close() { try { sock.destroy() } catch {} },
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
    console.log('=== [E2E Step 0] Building Go fusion-control v2, Go fusion-supervisor & TS dsh-harness-mesh ===')
    const { controlBin, supervisorBin } = buildGoBinaries(binDir)
    execFileSync(
      process.execPath,
      [path.join(MESH_ROOT, 'scripts/build-and-typecheck.mjs'), '--emit-dir', meshBuildDir, '--skip-tsc'],
      { stdio: 'inherit', env: process.env },
    )

    const accountMod = await import(pathToFileURL(path.join(meshBuildDir, 'account/index.js')).href)
    const devicenetMod = await import(pathToFileURL(path.join(meshBuildDir, 'devicenet/index.js')).href)

    const controlPort = await getFreePort()
    const supervisorPort = await getFreePort()
    const controlUrl = `http://127.0.0.1:${controlPort}`
    const supervisorUrl = `http://127.0.0.1:${supervisorPort}`

    const supApiKey = `hs_sup_${randomBytes(16).toString('hex')}`
    const supKeyFile = path.join(tmpDir, 'supervisor-api-key.txt')
    const turnSecretFile = path.join(tmpDir, 'turn-secret.txt')
    fs.writeFileSync(supKeyFile, `${supApiKey}\n`, { mode: 0o600 })
    fs.writeFileSync(turnSecretFile, 'e2e-coturn-secret\n', { mode: 0o600 })

    const slotLauncherPath = path.join(tmpDir, 'e2e-slot-launcher.mjs')
    const slotHostPath = path.join(tmpDir, 'slot-dsh-host.mjs')
    const slotConfigPath = path.join(tmpDir, 'slot-config.json')
    writeSlotLauncherShim(slotLauncherPath)
    writeSlotDshHost(slotHostPath, meshBuildDir, slotConfigPath)

    // Materialize the real DSH runtime profile from ../dsh-harness-mesh/profiles/dsh.yaml,
    // substituting only the slot entrypoint binary with our live @fusionsync/dsh-* host runner.
    const externalProfilesDir = path.join(tmpDir, 'external-profiles')
    fs.mkdirSync(externalProfilesDir, { recursive: true })
    const rawDshProfile = fs.readFileSync(path.join(MESH_ROOT, 'profiles', 'dsh.yaml'), 'utf8')
    const e2eDshProfile = rawDshProfile.replace('/opt/fusion/dsh/lib/bin.js', slotHostPath)
    assert.notEqual(e2eDshProfile, rawDshProfile, 'expected /opt/fusion/dsh/lib/bin.js in dsh-harness-mesh/profiles/dsh.yaml')
    fs.writeFileSync(path.join(externalProfilesDir, 'dsh.yaml'), e2eDshProfile, 'utf8')
    const profilesDirList = [path.join(REPO_ROOT, 'examples', 'profiles'), externalProfilesDir].join(path.delimiter)

    // ───────────────────────────────────────────────────────────────────────────
    // Step 1: Start Go fusion-control v2 & Go fusion-supervisor, setup admin & register host
    // ───────────────────────────────────────────────────────────────────────────
    console.log('\n=== [E2E Step 1] Starting Go fusion-control v2 & Go fusion-supervisor ===')
    controlProc = spawn(controlBin, [], {
      env: {
        ...process.env,
        FUSION_CONTROL_LISTEN_ADDR: `127.0.0.1:${controlPort}`,
        FUSION_CONTROL_PUBLIC_BASE_URL: controlUrl,
        FUSION_CONTROL_DB_DRIVER: 'sqlite',
        FUSION_CONTROL_DB_DSN: path.join(tmpDir, 'control.db'),
        FUSION_MODULE_COMPUTE: 'true',
        FUSION_COMPUTE_SUPERVISOR_TOKEN_FILE: supKeyFile,
        FUSION_CONTROL_TURN_URLS: 'turn:turn.example.com:3478?transport=udp',
        FUSION_CONTROL_TURN_SECRET_FILE: turnSecretFile,
        FUSION_CONTROL_COMPAT_PREFIXES: '/client',
      },
      stdio: ['ignore', 'pipe', 'pipe'],
    })
    controlProc.stdout.on('data', (d) => { controlLogs += d.toString('utf8') })
    controlProc.stderr.on('data', (d) => { controlLogs += d.toString('utf8') })

    supervisorProc = spawn(supervisorBin, [], {
      env: {
        ...process.env,
        FUSION_SUPERVISOR_LISTEN: `127.0.0.1:${supervisorPort}`,
        FUSION_SUPERVISOR_API_AUTH: 'bearer',
        FUSION_SUPERVISOR_API_KEY_FILE: supKeyFile,
        FUSION_SLOTS_MAX: '4',
        FUSION_STORAGE_ROOT: storageRoot,
        FUSION_RUN_DIR: runDir,
        FUSION_MODE: 'cloud_host',
        FUSION_BWRAP_BIN: slotLauncherPath,
        FUSION_NODE_BIN: process.execPath,
        FUSION_BOOTSTRAP_PATH: path.join(REPO_ROOT, 'runtime/serve/bootstrap.mjs'),
        FUSION_PROFILES_DIR: profilesDirList,
        FUSION_DEFAULT_PROFILE: 'static-web',
        FUSION_START_READY_TIMEOUT: '5s',
        FUSION_REVOKE_DEADLINE: '2s',
      },
      stdio: ['ignore', 'pipe', 'pipe'],
    })
    supervisorProc.stdout.on('data', (d) => { supervisorLogs += d.toString('utf8') })
    supervisorProc.stderr.on('data', (d) => { supervisorLogs += d.toString('utf8') })

    await waitForHealth(`${controlUrl}/healthz`, 'fusion-control', () => controlLogs)
    await waitForHealth(`${controlUrl}/readyz`, 'fusion-control /readyz', () => controlLogs)
    await waitForHealth(`${supervisorUrl}/healthz`, 'fusion-supervisor', () => supervisorLogs)

    // Standalone setup (initial admin) + verify 409 lock on second setup attempt.
    const setupRes = await fetch(`${controlUrl}/v1/auth/setup`, {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ username: 'admin', password: 'admin-password-123', displayName: 'E2E Admin' }),
    })
    const setupText = await setupRes.text()
    assert.equal(setupRes.status, 201, `setup failed: ${setupText}`)
    const setupData = JSON.parse(setupText)
    const adminToken = setupData.token
    const adminUserId = setupData.user.id
    assert.ok(adminToken && adminUserId)

    const secondSetup = await fetch(`${controlUrl}/v1/auth/setup`, {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ username: 'admin2', password: 'admin-password-123' }),
    })
    assert.equal(secondSetup.status, 409, 'second setup must be locked with 409 Conflict')

    // Write slot credentials so in-slot DSH authenticates to fusion-control.
    fs.writeFileSync(slotConfigPath, JSON.stringify({
      controlPlaneUrl: controlUrl,
      accessToken: adminToken,
      principal: { tenantId: 'default', userId: adminUserId, displayName: 'Cloud Instance' },
    }), { mode: 0o600 })

    // Register fixed-container supervisor host via POST /v1/hosts/register.
    const regHostRes = await fetch(`${controlUrl}/v1/hosts/register`, {
      method: 'POST',
      headers: { authorization: `Bearer ${adminToken}`, 'content-type': 'application/json' },
      body: JSON.stringify({ hostId: 'sup-e2e-1', baseUrl: supervisorUrl, provider: 'supervisor_slot' }),
    })
    assert.equal(regHostRes.status, 200, `register host failed: ${await regHostRes.text()}`)
    console.log('[E2E Step 1] PASS: fusion-control v2 setup locked & fusion-supervisor registered at /v1/hosts')

    // ───────────────────────────────────────────────────────────────────────────
    // Smoke A: Generic `static-web` profile (non-DSH, TCP ingress, HTTP healthz, proxy)
    // ───────────────────────────────────────────────────────────────────────────
    console.log('\n=== [Live Smoke A] Starting generic `static-web` profile & reaching it via proxy ===')
    const staticCreateRes = await fetch(`${controlUrl}/v1/instances`, {
      method: 'POST',
      headers: { authorization: `Bearer ${adminToken}`, 'content-type': 'application/json' },
      body: JSON.stringify({
        provider: 'supervisor_slot',
        profile: 'static-web',
        desiredState: 'running',
        startNow: true,
        spec: { limits: { cpu_milli: 500, memory_mib: 256, pids: 64 }, idle_suspend_seconds: 300 },
      }),
    })
    const staticCreateText = await staticCreateRes.text()
    assert.equal(staticCreateRes.status, 201, `create static-web instance failed: ${staticCreateText}`)
    const staticInst = JSON.parse(staticCreateText)
    assert.equal(staticInst.phase, 'running')
    assert.equal(staticInst.spec.profile, 'static-web')

    // Seed a static file in the instance workspace and fetch it through fusion-control -> fusion-supervisor proxy.
    const staticWsDir = path.join(storageRoot, 'instances', staticInst.id, 'workspace')
    fs.writeFileSync(path.join(staticWsDir, 'hello.txt'), 'HELLO_STATIC_WEB_PROFILE', 'utf8')

    const staticHealthRes = await fetch(`${controlUrl}/v1/instances/${staticInst.id}/proxy/healthz`, {
      headers: { authorization: `Bearer ${adminToken}` },
    })
    assert.equal(staticHealthRes.status, 200)
    const staticHealthJson = await staticHealthRes.json()
    assert.equal(staticHealthJson.status, 'ok')
    assert.equal(staticHealthJson.profile, 'static-web')

    const staticFileRes = await fetch(`${controlUrl}/v1/instances/${staticInst.id}/proxy/hello.txt`, {
      headers: { authorization: `Bearer ${adminToken}` },
    })
    assert.equal(staticFileRes.status, 200)
    assert.equal(await staticFileRes.text(), 'HELLO_STATIC_WEB_PROFILE')

    const staticDelRes = await fetch(`${controlUrl}/v1/instances/${staticInst.id}`, {
      method: 'DELETE',
      headers: { authorization: `Bearer ${adminToken}` },
    })
    assert.equal(staticDelRes.status, 200, `delete static-web instance failed: ${await staticDelRes.text()}`)
    console.log(`[Live Smoke A] PASS: generic static-web instance ${staticInst.id} served /healthz and /hello.txt through proxy & deleted cleanly!`)

    // ───────────────────────────────────────────────────────────────────────────
    // Smoke B (Step 2): Create DSH instance (profile="dsh"), boot once to backfill node_id, then suspend
    // ───────────────────────────────────────────────────────────────────────────
    console.log('\n=== [Live Smoke B / Step 2] Creating supervisor_slot instance with external DSH profile ===')
    const createInstRes = await fetch(`${controlUrl}/v1/instances`, {
      method: 'POST',
      headers: { authorization: `Bearer ${adminToken}`, 'content-type': 'application/json' },
      body: JSON.stringify({
        provider: 'supervisor_slot',
        profile: 'dsh',
        desiredState: 'running',
        startNow: true,
        spec: { limits: { cpu_milli: 1000, memory_mib: 512, pids: 128 }, idle_suspend_seconds: 600 },
      }),
    })
    const createInstText = await createInstRes.text()
    assert.equal(createInstRes.status, 201, `create instance failed: ${createInstText}`)
    const createdInst = JSON.parse(createInstText)
    const instanceId = createdInst.id
    assert.equal(createdInst.phase, 'running')

    // Wait for the in-slot fusion-devicenet to register and auto-backfill instances.node_id (zero DB FK!).
    let linkedNodeId = ''
    await waitUntil(async () => {
      const r = await fetch(`${controlUrl}/v1/instances/${instanceId}`, {
        headers: { authorization: `Bearer ${adminToken}` },
      })
      const j = await r.json()
      if (j.nodeId) {
        linkedNodeId = j.nodeId
        return true
      }
      return false
    }, 'instances.node_id automatic backfill', 5_000)

    // Suspend the instance (phase=suspended, desiredState=running) so Click-to-Wake will wake it!
    const suspRes = await fetch(`${controlUrl}/v1/instances/${instanceId}/suspend`, {
      method: 'POST',
      headers: { authorization: `Bearer ${adminToken}` },
    })
    assert.equal(suspRes.status, 200, `suspend failed: ${await suspRes.text()}`)

    // Pair desktop node via /v1/pair/start -> /v1/pair/exchange & start TS FusionDeviceNetService.
    const adminAccount = new accountMod.FusionAccountService(undefined, {
      controlPlaneUrl: controlUrl,
      accessToken: adminToken,
      principal: { tenantId: 'default', userId: adminUserId, displayName: 'E2E Admin' },
    })
    const pairCode = await adminAccount.startPairing(300)
    const desktopAccount = new accountMod.FusionAccountService()
    const pairedSnap = await desktopAccount.pairWithCode({
      controlPlaneUrl: controlUrl,
      code: pairCode.code,
      nodeId: 'desktop-e2e',
    })
    assert.equal(pairedSnap.signedIn, true)
    const desktopBearer = await desktopAccount.getAccessToken()

    const desktopNode = new devicenetMod.FusionDeviceNetService({
      account: desktopAccount,
      pathPrefix: '/v1/mesh',
      stateDir: path.join(tmpDir, 'desktop-state'),
      terminalId: 'desktop-e2e',
      kind: 'desktop',
      hostname: 'workstation.local',
      displayName: 'E2E Workstation',
    })
    cleanups.push(() => desktopNode.stop())
    const receivedOnDesktop = []
    desktopNode.onSignal((env) => receivedOnDesktop.push(env))
    await desktopNode.start()

    const dirBefore = await desktopNode.refreshDirectory()
    const instBefore = dirBefore.devices.find((d) => d.terminalId === instanceId)
    assert.ok(instBefore && instBefore.presence === 'suspended', `expected suspended instance node in directory: ${JSON.stringify(dirBefore.devices)}`)
    console.log(`[E2E Step 2] PASS: instance ${instanceId} auto-linked node ${linkedNodeId}, suspended, visible to paired desktop`)

    // ───────────────────────────────────────────────────────────────────────────
    // Step 3: Click-to-Wake (< 1.5s) via WakeHook
    // ───────────────────────────────────────────────────────────────────────────
    console.log('\n=== [E2E Step 3] Triggering Click-to-Wake (< 1.5s SLA) ===')
    const wakeStartMs = performance.now()
    const sigRes = await desktopNode.sendSignal(instanceId, 'offer', {
      sdp: 'v=0 v2-click-to-wake-offer',
    })
    assert.equal(sigRes.ok, true)
    assert.equal(sigRes.waking, true, 'first signal to suspended instance node must trigger WakeHook (waking=true)')

    const senderOf = (e) => (typeof e.from === 'string' ? e.from : (e.from?.nodeId ?? e.from_terminal_id))
    await waitUntil(
      () => receivedOnDesktop.some((e) => e.kind === 'answer' && senderOf(e) === instanceId),
      'woken instance answer signal over gorilla/websocket',
      4_000,
    )
    const wakeElapsedMs = Math.round(performance.now() - wakeStartMs)
    const answerEnv = receivedOnDesktop.find((e) => e.kind === 'answer' && senderOf(e) === instanceId)
    assert.equal(answerEnv.payload.sdp, 'v=0 woken-instance-answer')
    assert.equal(answerEnv.payload.receivedOfferSdp, 'v=0 v2-click-to-wake-offer')
    assert.equal(answerEnv.payload.fd3Closed, true)
    assert.ok(wakeElapsedMs < 1500, `Click-to-Wake latency ${wakeElapsedMs}ms exceeded 1500ms SLA`)
    console.log(`[E2E Step 3] PASS: Click-to-Wake completed in ${wakeElapsedMs}ms (< 1500ms)!`)

    // ───────────────────────────────────────────────────────────────────────────
    // Step 4: Data-plane /v1/instances/:id/proxy/* HTTP + RFC 6455 WS echo
    // ───────────────────────────────────────────────────────────────────────────
    console.log('\n=== [E2E Step 4] Verifying /v1/instances/:id/proxy/* HTTP + WebSocket ===')
    const proxyHttpRes = await fetch(`${controlUrl}/v1/instances/${instanceId}/proxy/api/session/list`, {
      method: 'POST',
      headers: { authorization: `Bearer ${desktopBearer}`, 'content-type': 'application/json' },
      body: JSON.stringify({}),
    })
    assert.equal(proxyHttpRes.status, 200)
    assert.equal(proxyHttpRes.headers.get('set-cookie'), null, 'Gatekeeper must strip Set-Cookie')
    const proxyJson = await proxyHttpRes.json()
    assert.equal(proxyJson.ok, true)
    assert.equal(proxyJson.instanceId, instanceId)

    const proxyWs = await openRawWebSocket(
      `ws://127.0.0.1:${controlPort}/v1/instances/${instanceId}/proxy/api/remote.mux`,
      { Authorization: `Bearer ${desktopBearer}` },
    )
    cleanups.push(() => proxyWs.close())
    proxyWs.sendText('V2_FULLSTACK_WS_OK')
    const echoed = await proxyWs.nextFrame(3_000)
    assert.equal(echoed.opcode, 0x01)
    assert.equal(echoed.payload.toString('utf8'), 'V2_FULLSTACK_WS_OK')
    console.log('[E2E Step 4] PASS: data-plane HTTP + Set-Cookie strip + WS echo verified!')

    // ───────────────────────────────────────────────────────────────────────────
    // Step 5: DELETE /v1/instances/:id severs WS (1008), reclaims slot, & archives node!
    // ───────────────────────────────────────────────────────────────────────────
    console.log('\n=== [E2E Step 5] Verifying DELETE /v1/instances/:id severs WS (1008) & archives node ===')
    const delStart = performance.now()
    const delRes = await fetch(`${controlUrl}/v1/instances/${instanceId}`, {
      method: 'DELETE',
      headers: { authorization: `Bearer ${adminToken}` },
    })
    assert.equal(delRes.status, 200, `delete instance failed: ${await delRes.text()}`)
    const delElapsedMs = Math.round(performance.now() - delStart)
    assert.ok(delElapsedMs < 2000, `Delete took ${delElapsedMs}ms`)

    const closeFrame = await proxyWs.nextFrame(2_000)
    assert.equal(closeFrame.opcode, 0x08)
    assert.equal(closeFrame.payload.readUInt16BE(0), 1008)

    // Verify associated node is ARCHIVED, NEVER hard-deleted!
    const nodeRes = await fetch(`${controlUrl}/v1/nodes/${linkedNodeId}`, {
      headers: { authorization: `Bearer ${adminToken}` },
    })
    assert.equal(nodeRes.status, 200, 'archived node must still exist in nodes table!')
    const nodeJson = await nodeRes.json()
    assert.equal(nodeJson.status, 'archived', 'node status must be archived after instance deletion')

    const capAfter = await (await fetch(`${supervisorUrl}/v1/capacity`, {
      headers: { authorization: `Bearer ${supApiKey}` },
    })).json()
    assert.equal(capAfter.slotsUsed, 0)
    console.log(`[E2E Step 5] PASS: instance deleted in ${delElapsedMs}ms, WS closed 1008, slot freed, node ${linkedNodeId} archived!`)
    console.log('\nALL V2 THREE-LAYER FULLSTACK E2E VERIFICATION GATES PASSED 100%!')
  } catch (err) {
    if (controlLogs) console.error('\n--- fusion-control logs ---\n' + controlLogs)
    if (supervisorLogs) console.error('\n--- fusion-supervisor logs ---\n' + supervisorLogs)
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
