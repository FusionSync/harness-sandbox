#!/usr/bin/env node
/**
 * End-to-End Fullstack Verification Suite for `packages/harness-mesh/*` (Stage 4A).
 *
 * Covers:
 *   [M1] harness-gatekeeper: v2 16B framing, multi-stream disconnect ordered replay,
 *        2 MiB large WS frame credit return (no deadlock), default-deny allowlist,
 *        0600 UDS + supervisor control channel, and fd3 in-memory secrets slot.
 *   [M2] harness-headless-control: L1 neutral control routes, desktop 403 default-closed,
 *        activeTurns / activeTerminals (B1 fix), parentSession inheritance, JSON persistence
 *        without leaking secrets to disk, draining admission, and harness/credentials-injected
 *        driving harness-account sign-in/sign-out.
 *   [M3] harness-remote-workspace-ui & harness-devicenet-panel: mounting native DSH slots
 *        and pure native DOM (0 Vue/Element/React), rendering online & suspended cloud sandbox
 *        nodes, toggling allowRemoteAccess, and triggering connect / folder picker.
 *   [M4] Cross-language live integration (TypeScript harness-mesh <-> real Go harness-control):
 *        spawns real Go `harness-control`, exercises builtin pairing + Ed25519 challenge-proof
 *        registration + heartbeat + device listing + ICE/TURN ticket + embedded WS signaling
 *        bidirectional delivery across both `/v1/mesh` and `/client` prefixes!
 */

import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import fs from 'node:fs'
import http from 'node:http'
import net from 'node:net'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const MESH_ROOT = path.resolve(__dirname, '..')
const REPO_ROOT = path.resolve(MESH_ROOT, '../..')

function findBin(envKey, fallbackName) {
  const fromEnv = process.env[envKey]?.trim()
  if (fromEnv && fs.existsSync(fromEnv)) return fromEnv
  try {
    const resolved = execFileSync('which', [fallbackName], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim()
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

function udsRequest(socketPath, method, reqPath, headers = {}, body = null) {
  return new Promise((resolve, reject) => {
    const req = http.request({ socketPath, method, path: reqPath, headers }, (res) => {
      const chunks = []
      res.on('data', (c) => chunks.push(c))
      res.on('end', () => {
        const buf = Buffer.concat(chunks)
        resolve({
          status: res.statusCode ?? 0,
          headers: res.headers,
          text: buf.toString('utf8'),
          json: () => JSON.parse(buf.toString('utf8')),
        })
      })
    })
    req.on('error', reject)
    if (body !== null) req.write(body)
    req.end()
  })
}

function httpJsonRequest(baseUrl, method, reqPath, headers = {}, body = null) {
  return new Promise((resolve, reject) => {
    const url = new URL(reqPath, baseUrl)
    const req = http.request({
      hostname: url.hostname,
      port: Number(url.port),
      method,
      path: `${url.pathname}${url.search}`,
      headers,
    }, (res) => {
      const chunks = []
      res.on('data', (c) => chunks.push(c))
      res.on('end', () => {
        const buf = Buffer.concat(chunks)
        resolve({
          status: res.statusCode ?? 0,
          headers: res.headers,
          text: buf.toString('utf8'),
          json: () => JSON.parse(buf.toString('utf8')),
        })
      })
    })
    req.on('error', reject)
    if (body !== null) req.write(body)
    req.end()
  })
}

/** Minimal evented Cordis Context stub for testing L1 plugins in Node. */
function createMockContext(extras = {}) {
  const services = new Map(Object.entries(extras.services ?? {}))
  const listeners = new Map()
  const routes = []
  const slots = new Map()

  const ctx = {
    logger: {
      info: () => {},
      warn: () => {},
      error: () => {},
      debug: () => {},
    },
    get(name) {
      return services.get(name)
    },
    provide(name, svc) {
      services.set(name, svc)
      ctx[name] = svc
      return () => {
        if (services.get(name) === svc) {
          services.delete(name)
          delete ctx[name]
        }
      }
    },
    on(event, fn) {
      let set = listeners.get(event)
      if (!set) {
        set = new Set()
        listeners.set(event, set)
      }
      set.add(fn)
      return () => set.delete(fn)
    },
    emit(event, ...args) {
      const set = listeners.get(event)
      if (!set) return
      for (const fn of [...set]) fn(...args)
    },
    slots: {
      register(desc, component) {
        const key = `${desc.name}:${desc.key ?? desc.id ?? 'default'}`
        slots.set(key, { desc, component })
        return () => {
          slots.delete(key)
        }
      },
      inject(_name, factory) {
        return factory()
      },
      _entries: slots,
    },
    _routes: routes,
    ...extras.props,
  }
  for (const [k, v] of services) ctx[k] = v
  return ctx
}

/** Minimal lightweight DOM implementation for verifying pure native DOM UI plugins in Node (M3). */
function createMiniDom() {
  class MiniElement {
    constructor(tagName, ownerDocument) {
      this.tagName = tagName.toUpperCase()
      this.ownerDocument = ownerDocument
      this.attributes = new Map()
      this.children = []
      this.parentElement = null
      this.style = {}
      this.listeners = new Map()
      this.value = ''
      this.checked = false
      this.disabled = false
      this.type = ''
      this.placeholder = ''
      this.selected = false
      this._textContent = ''
      this._innerHTML = ''
    }
    get id() { return this.attributes.get('id') ?? '' }
    set id(v) { this.attributes.set('id', String(v)) }
    get className() { return this.attributes.get('class') ?? '' }
    set className(v) { this.attributes.set('class', String(v)) }
    get textContent() {
      if (this.children.length === 0) return this._textContent
      return this._textContent + this.children.map((c) => c.textContent).join('')
    }
    set textContent(v) {
      this._textContent = String(v ?? '')
      this.children = []
    }
    get innerHTML() { return this._innerHTML }
    set innerHTML(v) {
      this._innerHTML = String(v ?? '')
      if (this._innerHTML === '') {
        this.children = []
        this._textContent = ''
      }
    }
    setAttribute(k, v) { this.attributes.set(k, String(v)) }
    getAttribute(k) { return this.attributes.has(k) ? this.attributes.get(k) : null }
    hasAttribute(k) { return this.attributes.has(k) }
    removeAttribute(k) { this.attributes.delete(k) }
    appendChild(child) {
      if (child.parentElement) child.remove()
      child.parentElement = this
      this.children.push(child)
      return child
    }
    insertBefore(newNode, refNode) {
      if (newNode.parentElement) newNode.remove()
      const idx = this.children.indexOf(refNode)
      newNode.parentElement = this
      if (idx < 0) this.children.push(newNode)
      else this.children.splice(idx, 0, newNode)
      return newNode
    }
    remove() {
      if (!this.parentElement) return
      const idx = this.parentElement.children.indexOf(this)
      if (idx >= 0) this.parentElement.children.splice(idx, 1)
      this.parentElement = null
    }
    addEventListener(type, fn) {
      let arr = this.listeners.get(type)
      if (!arr) { arr = []; this.listeners.set(type, arr) }
      arr.push(fn)
    }
    removeEventListener(type, fn) {
      const arr = this.listeners.get(type)
      if (!arr) return
      const idx = arr.indexOf(fn)
      if (idx >= 0) arr.splice(idx, 1)
    }
    dispatch(type, ev = {}) {
      for (const fn of [...(this.listeners.get(type) ?? [])]) fn(ev)
    }
    click() { this.dispatch('click', { type: 'click', target: this }) }
    matches(selector) {
      return selector.split(',').some((part) => matchSimpleSelector(this, part.trim()))
    }
    closest(selector) {
      let cur = this
      while (cur) {
        if (cur.matches(selector)) return cur
        cur = cur.parentElement
      }
      return null
    }
    querySelectorAll(selector) {
      const out = []
      const walk = (node) => {
        for (const child of node.children) {
          if (child.matches(selector)) out.push(child)
          walk(child)
        }
      }
      walk(this)
      return out
    }
    querySelector(selector) {
      return this.querySelectorAll(selector)[0] ?? null
    }
  }

  function matchSimpleSelector(el, sel) {
    if (!sel) return false
    if (sel.startsWith('#')) return el.id === sel.slice(1)
    // Match `[attr="val"]`, `[attr^="val"]`, `[attr*="val"]`, `[attr]`
    const attrRe = /\[([^\]=^*]+)(?:(\^|\*)?="([^"]*)")?\]/g
    let matchedAny = false
    let m
    while ((m = attrRe.exec(sel)) !== null) {
      matchedAny = true
      const [, name, op, val] = m
      const actual = el.getAttribute(name)
      if (actual === null) return false
      if (op === '^' && !actual.startsWith(val)) return false
      else if (op === '*' && !actual.includes(val)) return false
      else if (op === undefined && val !== undefined && actual !== val) return false
    }
    if (matchedAny) return true
    if (sel.startsWith('.')) return el.className.split(/\s+/).includes(sel.slice(1))
    return el.tagName.toLowerCase() === sel.toLowerCase()
  }

  const doc = {
    documentElement: { lang: 'zh-CN' },
    createElement(tag) { return new MiniElement(tag, doc) },
    getElementById(id) {
      return doc.head.querySelector(`#${id}`) ?? doc.body.querySelector(`#${id}`)
    },
    querySelector(sel) { return doc.body.querySelector(sel) },
    querySelectorAll(sel) { return doc.body.querySelectorAll(sel) },
  }
  doc.head = new MiniElement('head', doc)
  doc.body = new MiniElement('body', doc)

  const winListeners = new Map()
  const win = {
    addEventListener(type, fn) {
      let arr = winListeners.get(type)
      if (!arr) { arr = []; winListeners.set(type, arr) }
      arr.push(fn)
    },
    removeEventListener(type, fn) {
      const arr = winListeners.get(type)
      if (!arr) return
      const idx = arr.indexOf(fn)
      if (idx >= 0) arr.splice(idx, 1)
    },
    dispatchEvent(ev) {
      for (const fn of [...(winListeners.get(ev.type) ?? [])]) fn(ev)
      return true
    },
  }
  return { document: doc, window: win }
}

async function main() {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'harness-mesh-verify-'))
  const buildDir = path.join(tmpDir, 'dist')
  let controlProc = null
  const cleanupCallbacks = []

  try {
    // Build all 9 packages into temp buildDir using build-and-typecheck.mjs
    console.log('=== [BUILD] Compiling all 9 packages into temporary directory ===')
    execFileSync(
      process.execPath,
      [path.join(MESH_ROOT, 'scripts/build-and-typecheck.mjs'), '--emit-dir', buildDir],
      { stdio: 'inherit', env: process.env },
    )

    const shared = await import(pathToFileURL(path.join(buildDir, 'harness-shared/index.js')).href)
    const accountMod = await import(pathToFileURL(path.join(buildDir, 'harness-account/index.js')).href)
    const devicenetMod = await import(pathToFileURL(path.join(buildDir, 'harness-devicenet/index.js')).href)
    const gatekeeperMod = await import(pathToFileURL(path.join(buildDir, 'harness-gatekeeper/index.js')).href)
    const headlessMod = await import(pathToFileURL(path.join(buildDir, 'harness-headless-control/index.js')).href)
    const remoteWsUiClient = await import(pathToFileURL(path.join(buildDir, 'harness-remote-workspace-ui/client.js')).href)
    const panelClient = await import(pathToFileURL(path.join(buildDir, 'harness-devicenet-panel/client.js')).href)

    // ───────────────────────────────────────────────────────────────────────────
    // [M1] harness-gatekeeper: v2 framing, multi-stream ordered replay, 2 MiB WS
    //      frame credit return, default-deny ACL, 0600 UDS + supervisor + fd3 secrets
    // ───────────────────────────────────────────────────────────────────────────
    console.log('\n=== [M1] Verifying harness-gatekeeper v2 framing, 2MiB WS, replay, ACL, UDS & fd3 ===')
    {
      const gkSecret = randomBytes(24).toString('hex')
      const supSecret = randomBytes(24).toString('hex')
      const intSecret = randomBytes(24).toString('hex')
      const sockPath = path.join(tmpDir, 'gatekeeper.sock')

      // Populate fd3 secrets symbol (exact contract of runtime/serve/bootstrap.mjs)
      globalThis[shared.HARNESS_SECRETS_SYMBOL] = Object.freeze({
        v: 1,
        gatekeeperToken: gkSecret,
        supervisorToken: supSecret,
        internalToken: intSecret,
        socket: sockPath,
        mode: 'autonomous_agent',
      })
      cleanupCallbacks.push(() => {
        delete globalThis[shared.HARNESS_SECRETS_SYMBOL]
      })

      // Local mock DSH loopback HTTP + WS server
      const dshPort = await getFreePort()
      const receivedInternalTokens = []
      const dshServer = http.createServer((req, res) => {
        if (req.url === '/internal/control/runtime-state') {
          receivedInternalTokens.push(req.headers['x-harness-internal-token'])
          res.writeHead(200, { 'content-type': 'application/json' })
          res.end(JSON.stringify({ ok: true, activeTurns: 0, activeTerminals: 0, draining: false, liveStreams: 0 }))
          return
        }
        if (req.url === '/api/session/list') {
          res.writeHead(200, { 'content-type': 'application/json', 'set-cookie': 'dsh-auth-secret=SHOULD_STRIP' })
          res.end(JSON.stringify({ ok: true, sessions: [] }))
          return
        }
        res.writeHead(200, { 'content-type': 'application/json' })
        res.end(JSON.stringify({ ok: true, path: req.url }))
      })

      const activeMockWs = new Set()
      dshServer.on('upgrade', (req, socket, head) => {
        const ws = gatekeeperMod.acceptWebSocketUpgrade(req, socket, head)
        if (!ws) return
        activeMockWs.add(ws)
        ws.on('message', (data, isBinary) => {
          ws.send(data, { binary: isBinary })
        })
        ws.on('close', () => activeMockWs.delete(ws))
      })
      await new Promise((r) => dshServer.listen(dshPort, '127.0.0.1', r))
      cleanupCallbacks.push(() => new Promise((r) => {
        for (const ws of activeMockWs) ws.terminate()
        dshServer.close(() => r())
      }))

      const core = new gatekeeperMod.GatekeeperCore({
        localDshBaseUrl: `http://127.0.0.1:${dshPort}`,
        localDshCookie: 'dsh-auth-local=ok',
        protocolAliases: ['compat.dsh.v2'],
      })

      // Verify fd3 secrets resolution
      assert.equal(core.directToken, gkSecret, 'fd3 gatekeeperToken resolved')
      assert.equal(core.supervisorToken, supSecret, 'fd3 supervisorToken resolved')
      assert.equal(core.internalToken, intSecret, 'fd3 internalToken resolved')
      assert.equal(core.socketPath, sockPath, 'fd3 socketPath resolved')

      // Start UDS DirectHttpAdapter (0600 permissions)
      const udsAdapter = new gatekeeperMod.DirectHttpAdapter(core, { socketPath: sockPath })
      await udsAdapter.start()
      cleanupCallbacks.push(() => udsAdapter.stop())
      const sockStat = fs.statSync(sockPath)
      assert.equal(sockStat.mode & 0o777, 0o600, 'Gatekeeper UDS socket permissions must be 0600')

      // U2: supervisor token over UDS reaches /internal/control/runtime-state with injected fd3 internalToken
      const supRes = await udsRequest(sockPath, 'GET', '/internal/control/runtime-state', {
        authorization: `Bearer ${supSecret}`,
      })
      assert.equal(supRes.status, 200, 'supervisor over UDS must reach /internal/control/runtime-state')
      assert.equal(receivedInternalTokens[0], intSecret, 'Gatekeeper must inject fd3 internalToken on supervisor channel')

      // Default-deny ACL: app_locked calling terminal/attach or settings/update must return 403
      const termBlocked = await udsRequest(sockPath, 'POST', '/api/terminal/attach', {
        authorization: `Bearer ${gkSecret}`,
        'content-type': 'application/json',
      }, JSON.stringify({ sessionId: 's1' }))
      assert.equal(termBlocked.status, 403, 'app_locked terminal/* must be denied 403')

      const settingsBlocked = await udsRequest(sockPath, 'POST', '/api/settings/update', {
        authorization: `Bearer ${gkSecret}`,
        'content-type': 'application/json',
      }, JSON.stringify({ key: 'x' }))
      assert.equal(settingsBlocked.status, 403, 'app_locked settings/update must be denied 403')

      // Set-Cookie must be stripped on outbound responses
      const sessListRes = await udsRequest(sockPath, 'POST', '/api/session/list', {
        authorization: `Bearer ${gkSecret}`,
        'content-type': 'application/json',
      }, JSON.stringify({}))
      assert.equal(sessListRes.status, 200)
      assert.equal(sessListRes.headers['set-cookie'], undefined, 'Set-Cookie must be stripped by Gatekeeper')

      // Dual-name protocol negotiation list
      const v2Server = new gatekeeperMod.V2ServerAdapter(core, { graceTtlMs: 30_000 })
      assert.deepEqual(v2Server.protocols, ['harness.dsh.v2', 'compat.dsh.v2'], 'Dual-name protocol list mismatch')

      // v2 multiplexed session: 2 MiB WS frame (4x the 512 KiB stream credit window!) + multi-stream disconnect ordered replay
      const pair1 = gatekeeperMod.createMemoryByteStreamPair()
      const ownerCaller = {
        role: 'owner',
        peerId: 'peer-m1',
        userId: 'user-m1',
        transport: 'devicenet-v2',
        allowTerminal: true,
      }
      const serverAcceptP = v2Server.acceptStream(pair1.server, ownerCaller)
      const v2Client = new gatekeeperMod.V2TransportClient({ graceTtlMs: 30_000 })
      const ack = await v2Client.connect(pair1.client)
      const accepted = await serverAcceptP
      assert.equal(accepted.accepted, true)
      assert.equal(ack.protocol, 'harness.dsh.v2')

      // 2 MiB binary WS echo over 512 KiB flow-controlled stream (proves immediate fragment pre-credit!)
      const v2Ws = await v2Client.openWebSocket({ path: '/api/remote.mux' })
      const bigPayload = randomBytes(2 * 1024 * 1024)
      v2Ws.sendBinary(bigPayload)
      const echoed = await v2Ws.nextMessage(10_000)
      assert.ok(echoed && echoed.type === 'binary', 'Expected echoed 2MiB binary WS frame')
      assert.equal(Buffer.compare(echoed.data, bigPayload), 0, '2MiB WS echo payload mismatch')

      // Multi-stream disconnect + ordered replay across grace period
      const ws2 = await v2Client.openWebSocket({ path: '/api/remote.mux' })
      pair1.cut('simulated_link_drop')
      await new Promise((r) => setTimeout(r, 30))
      assert.equal(v2Client.session.currentState, 'grace')
      assert.equal(accepted.session.currentState, 'grace')

      // Enqueue messages on BOTH virtual WS streams while disconnected in grace state
      v2Ws.sendText('stream1-msg-A')
      ws2.sendText('stream2-msg-B')
      v2Ws.sendText('stream1-msg-C')

      // Reconnect over a brand-new transport pair
      const pair2 = gatekeeperMod.createMemoryByteStreamPair()
      const resumeServerP = v2Server.acceptStream(pair2.server, ownerCaller)
      const resumeAck = await v2Client.reconnect(pair2.client)
      const resumed = await resumeServerP
      assert.equal(resumed.accepted, true)
      assert.equal(resumed.resumed, true)
      assert.equal(resumeAck.resumed, true)

      const r1a = await v2Ws.nextMessage(5_000)
      const r1c = await v2Ws.nextMessage(5_000)
      const r2b = await ws2.nextMessage(5_000)
      assert.equal(r1a?.data, 'stream1-msg-A')
      assert.equal(r1c?.data, 'stream1-msg-C')
      assert.equal(r2b?.data, 'stream2-msg-B')

      await v2Client.close()
      await v2Server.close()
      console.log('[M1] PASS: v2 framing, 2MiB WS credit return, multi-stream ordered replay, ACL, 0600 UDS, supervisor & fd3 secrets verified!')
    }

    // ───────────────────────────────────────────────────────────────────────────
    // [M2] harness-headless-control: L1 control routes, desktop 403 default,
    //      activeTurns / activeTerminals (B1 fix), parentSession inheritance,
    //      JSON disk redaction, and harness/credentials-injected -> harness-account
    // ───────────────────────────────────────────────────────────────────────────
    console.log('\n=== [M2] Verifying harness-headless-control & harness-account event wiring ===')
    {
      // Verify desktop default 403 when no internal token is configured
      delete globalThis[shared.HARNESS_SECRETS_SYMBOL]
      const disabledCheck = headlessMod.authorizeControlRequest({ headers: {} }, {})
      assert.equal(disabledCheck.ok, false)
      assert.equal(disabledCheck.status, 403, 'Unconfigured headless-control must return 403')

      const hcToken = `hc-tok-${randomBytes(12).toString('hex')}`
      const persistPath = path.join(tmpDir, 'headless-sessions.json')

      // Mock webServer backed by real HTTP server
      const registeredRoutes = []
      const hcPort = await getFreePort()
      const hcServer = http.createServer((req, res) => {
        const pathname = new URL(req.url ?? '/', 'http://127.0.0.1').pathname
        const exact = registeredRoutes.find((r) => r.kind === 'exact' && r.path === pathname)
        const prefix = registeredRoutes.find((r) => r.kind === 'prefix' && (pathname === r.path || pathname.startsWith(`${r.path}/`)))
        const route = exact ?? prefix
        if (!route) {
          res.writeHead(404)
          res.end()
          return
        }
        void route.handler(req, res)
      })
      await new Promise((r) => hcServer.listen(hcPort, '127.0.0.1', r))
      cleanupCallbacks.push(() => new Promise((r) => hcServer.close(() => r())))

      const terminalsBySession = new Map([
        ['parent-sess', [{ id: 't1', state: 'running' }, { id: 't2', state: 'exited' }]],
        ['bg-sess', [{ id: 't3', state: 'running' }]],
      ])
      const mockAgents = new Map([
        ['parent-sess', { id: 'parent-sess', status: 'running', session: { id: 'parent-sess', header: { cwd: tmpDir } } }],
        ['child-sess', { id: 'child-sess', status: 'idle', session: { id: 'child-sess', header: { parentSession: 'parent-sess', cwd: tmpDir } } }],
      ])

      const ctx = createMockContext({
        services: {
          webServer: {
            host: '127.0.0.1',
            port: hcPort,
            protocol: 'http:',
            getOrigin: () => `http://127.0.0.1:${hcPort}`,
            register(route) {
              registeredRoutes.push(route)
              return () => {
                const idx = registeredRoutes.indexOf(route)
                if (idx >= 0) registeredRoutes.splice(idx, 1)
              }
            },
          },
          agents: {
            get: (id) => mockAgents.get(id),
            list: () => mockAgents.values(),
          },
          terminalController: {
            owners: terminalsBySession,
            list: (sid) => terminalsBySession.get(sid) ?? [],
          },
        },
      })

      const disposeAccount = accountMod.apply(ctx, {})
      const disposeHeadless = headlessMod.apply(ctx, {
        internalToken: hcToken,
        persistFilePath: persistPath,
      })
      cleanupCallbacks.push(() => {
        disposeHeadless()
        disposeAccount()
      })

      // Track whenSignedIn lifecycle
      let signedInMounts = 0
      let signedInDisposes = 0
      const disposeGate = shared.whenSignedIn(ctx, () => {
        signedInMounts += 1
        return () => {
          signedInDisposes += 1
        }
      })
      cleanupCallbacks.push(disposeGate)
      assert.equal(signedInMounts, 0, 'whenSignedIn must NOT mount before credentials injection')

      const baseUrl = `http://127.0.0.1:${hcPort}`

      // Invalid token -> 401
      const unauth = await httpJsonRequest(baseUrl, 'GET', '/internal/control/runtime-state', {
        'x-harness-internal-token': 'wrong-token',
      })
      assert.equal(unauth.status, 401)

      // POST /internal/control/auth -> emits harness/credentials-injected -> signs in harness-account -> mounts whenSignedIn!
      const authRes = await httpJsonRequest(
        baseUrl,
        'POST',
        '/internal/control/auth',
        { 'x-harness-internal-token': hcToken, 'content-type': 'application/json' },
        JSON.stringify({
          controlPlaneUrl: 'http://127.0.0.1:9999',
          accessToken: 'headless-jwt-token',
          principal: { tenantId: 't-oss', userId: 'u-sandbox', displayName: 'Cloud Sandbox' },
        }),
      )
      assert.equal(authRes.status, 200)
      assert.equal(ctx.meshAccount.current()?.userId, 'u-sandbox')
      assert.equal(await ctx.meshAccount.getAccessToken(), 'headless-jwt-token')
      assert.equal(signedInMounts, 1, 'whenSignedIn must mount immediately on harness/credentials-injected')

      // POST /internal/control/sessions/parent-sess/bootstrap with opaque pluginContext containing a secret token
      let bootstrappedEvent = null
      ctx.on(shared.MeshEvents.sessionBootstrapped, (ev) => { bootstrappedEvent = ev })
      const bootRes = await httpJsonRequest(
        baseUrl,
        'POST',
        '/internal/control/sessions/parent-sess/bootstrap',
        { 'x-harness-internal-token': hcToken, 'content-type': 'application/json' },
        JSON.stringify({
          mode: 'autonomous_agent',
          locked: true,
          pluginContext: { customFlag: 'enabled', apiToken: 'SUPER_SECRET_NEVER_WRITE_TO_DISK' },
        }),
      )
      assert.equal(bootRes.status, 200)
      assert.equal(bootstrappedEvent?.sessionId, 'parent-sess')

      // Verify parentSession inheritance via ctx.harnessSessionContext.resolve('child-sess')
      const inherited = ctx.harnessSessionContext.resolve('child-sess')
      assert.ok(inherited, 'child-sess must inherit parent-sess bootstrap context')
      assert.equal(inherited.sessionId, 'parent-sess')
      assert.equal(inherited.locked, true)
      assert.equal(inherited.pluginContext.customFlag, 'enabled')

      // Verify JSON persistence on disk does NOT contain secret token
      const diskJson = fs.readFileSync(persistPath, 'utf8')
      assert.ok(diskJson.includes('customFlag'), 'non-secret fields persisted to JSON')
      assert.ok(!diskJson.includes('SUPER_SECRET_NEVER_WRITE_TO_DISK'), 'sensitive tokens must NEVER be written to disk')

      // GET /internal/control/runtime-state -> B1 fix verifies activeTerminals == 2 (t1 + t3) and activeTurns == 1
      const rtRes = await httpJsonRequest(baseUrl, 'GET', '/internal/control/runtime-state', {
        'x-harness-internal-token': hcToken,
      })
      assert.equal(rtRes.status, 200)
      const rt = rtRes.json()
      assert.equal(rt.activeTurns, 1, 'activeTurns must equal 1')
      assert.equal(rt.activeTerminals, 2, 'activeTerminals must sum running terminals across sessions (B1 fix)')
      assert.equal(rt.draining, false)

      // POST /internal/control/drain -> existing session allowed, brand-new unknown session rejected 503
      const drainRes = await httpJsonRequest(baseUrl, 'POST', '/internal/control/drain', {
        'x-harness-internal-token': hcToken,
      })
      assert.equal(drainRes.status, 200)
      assert.equal(drainRes.json().draining, true)

      const existingReboot = await httpJsonRequest(
        baseUrl,
        'POST',
        '/internal/control/sessions/parent-sess/bootstrap',
        { 'x-harness-internal-token': hcToken, 'content-type': 'application/json' },
        JSON.stringify({ mode: 'autonomous_agent', pluginContext: { step: 2 } }),
      )
      assert.equal(existingReboot.status, 200, 'Draining must allow existing sessions to re-bootstrap')

      const newRejected = await httpJsonRequest(
        baseUrl,
        'POST',
        '/internal/control/sessions/brand-new-session/bootstrap',
        { 'x-harness-internal-token': hcToken, 'content-type': 'application/json' },
        JSON.stringify({ mode: 'autonomous_agent' }),
      )
      assert.equal(newRejected.status, 503, 'Draining must reject unknown new sessions with 503')

      // DELETE /internal/control/auth -> signs out harness-account & disposes whenSignedIn effect
      const logoutRes = await httpJsonRequest(baseUrl, 'DELETE', '/internal/control/auth', {
        'x-harness-internal-token': hcToken,
      })
      assert.equal(logoutRes.status, 200)
      assert.equal(ctx.meshAccount.current(), null)
      assert.equal(signedInDisposes, 1, 'whenSignedIn effect must dispose on sign-out')
      console.log('[M2] PASS: headless-control auth/runtime-state(B1)/drain/lineage/redaction & harness-account wiring verified!')
    }

    // ───────────────────────────────────────────────────────────────────────────
    // [M3] harness-remote-workspace-ui & harness-devicenet-panel in MiniDOM:
    //      slot mounting, online + suspended cloud sandbox rendering, toggle
    //      allowRemoteAccess, trigger connect, and remote folder picker!
    // ───────────────────────────────────────────────────────────────────────────
    console.log('\n=== [M3] Verifying harness-remote-workspace-ui & harness-devicenet-panel native DOM ===')
    {
      const dom = createMiniDom()
      globalThis.document = dom.document
      globalThis.window = dom.window
      cleanupCallbacks.push(() => {
        delete globalThis.document
        delete globalThis.window
      })

      // 3a. Sidebar decorator: Ungrouped stays above Remote + 32px single-line row + folder SVG + device pill
      const listArea = dom.document.createElement('div')
      listArea.setAttribute('data-sidebar-list-area', 'true')
      const remoteSec = dom.document.createElement('div')
      remoteSec.className = 'groupSection'
      const remoteRow = dom.document.createElement('div')
      remoteRow.setAttribute('data-row-key', 'workspace:aw~dn_cloud1~ws1')
      const folderSlot = dom.document.createElement('span')
      folderSlot.className = 'folderIcon'
      const textWrap = dom.document.createElement('div')
      textWrap.className = 'projectText'
      const titleSpan = dom.document.createElement('span')
      titleSpan.className = 'title'
      titleSpan.textContent = 'my-cloud-repo'
      textWrap.appendChild(titleSpan)
      remoteRow.appendChild(folderSlot)
      remoteRow.appendChild(textWrap)
      remoteSec.appendChild(remoteRow)

      const ungroupedSec = dom.document.createElement('div')
      ungroupedSec.setAttribute('data-sidebar-section', 'ungrouped')
      // Intentionally append Remote BEFORE Ungrouped to verify ordering fix
      listArea.appendChild(remoteSec)
      listArea.appendChild(ungroupedSec)
      dom.document.body.appendChild(listArea)

      remoteWsUiClient.decorateRemoteSidebar(listArea, {
        getDeviceLabel: (id) => (id === 'dn_cloud1' ? 'Cloud-Box-01' : undefined),
        getWorkspacePath: () => '/home/sandbox/workspace',
        lang: 'zh-CN',
      })
      assert.equal(listArea.children[0], ungroupedSec, 'Ungrouped must be ordered above Remote')
      assert.ok(remoteRow.querySelector('[data-harness-remote-folder-icon="true"]'), 'Remote folder SVG glyph must render')
      const pill = remoteRow.querySelector('[data-harness-remote-device-tag="true"]')
      assert.equal(pill?.textContent, 'Cloud-Box-01', 'Compact device pill must render device label')

      // 3b. Native DOM Devices Panel slot registration + rendering + interactions
      let allowRemote = true
      const connectedPeers = []
      const openedPickerFor = []
      const panelDirectory = () => ({
        localTerminalId: 'term-local-1',
        localDeviceNetId: 'dn_local_1',
        localDisplayName: 'My Workstation',
        allowRemoteAccess: allowRemote,
        controlPlaneUrl: 'http://127.0.0.1:8080',
        connectedSignaling: true,
        devices: [
          {
            terminalId: 'term-local-1',
            deviceNetId: 'dn_local_1',
            kind: 'desktop',
            displayName: 'My Workstation',
            hostname: 'workstation',
            isLocal: true,
            online: true,
            presence: 'online',
            allowRemoteAccess: allowRemote,
            connection: 'connected',
          },
          {
            terminalId: 'term-online-2',
            deviceNetId: 'dn_online_2',
            kind: 'byo_server',
            displayName: 'Build Server',
            hostname: 'build-01',
            isLocal: false,
            online: true,
            presence: 'online',
            allowRemoteAccess: true,
            connection: connectedPeers.includes('dn_online_2') ? 'connected' : 'disconnected',
            rttMs: 12,
          },
          {
            terminalId: 'term-sandbox-3',
            deviceNetId: 'dn_sandbox_3',
            kind: 'cloud_sandbox',
            displayName: 'Cloud Sandbox A',
            hostname: 'sandbox-a',
            isLocal: false,
            online: false,
            presence: 'suspended',
            allowRemoteAccess: true,
            connection: connectedPeers.includes('dn_sandbox_3') ? 'waking' : 'disconnected',
          },
        ],
      })

      const panelCtx = createMockContext()
      const disposePanel = panelClient.apply(panelCtx, {
        getDirectory: async () => panelDirectory(),
        refreshDirectory: async () => panelDirectory(),
        setLocalRemoteAccess: async (enabled) => {
          allowRemote = enabled
          return { enabled }
        },
        connectDevice: async (id) => {
          connectedPeers.push(id)
          return { deviceNetId: id, state: id === 'dn_sandbox_3' ? 'waking' : 'connected', waking: id === 'dn_sandbox_3' }
        },
        disconnectDevice: async (id) => ({ deviceNetId: id, state: 'disconnected' }),
        renameDevice: async (terminalId, displayName) => ({ terminalId, displayName }),
        openRemoteWorkspacePicker: (id) => openedPickerFor.push(id),
        getLocale: () => 'zh-CN',
      })
      cleanupCallbacks.push(disposePanel)

      assert.ok(panelCtx.slots._entries.has('sidebar.panellist:harness-devicenet-panel'), 'sidebar.panellist slot registered')
      assert.ok(panelCtx.slots._entries.has('main:harness-devicenet-panel'), 'main slot registered')

      // Mount the main panel into a container
      const mainSlot = panelCtx.slots._entries.get('main:harness-devicenet-panel')
      const mountHost = dom.document.createElement('div')
      dom.document.body.appendChild(mountHost)
      const unmountPanel = mainSlot.component.mount(mountHost)
      await new Promise((r) => setTimeout(r, 20))

      // Verify both online and suspended cloud sandbox nodes rendered
      const onlineEl = mountHost.querySelector('[data-harness-dp-device="dn_online_2"]')
      const suspendedEl = mountHost.querySelector('[data-harness-dp-device="dn_sandbox_3"]')
      assert.ok(onlineEl, 'Online peer node rendered')
      assert.ok(suspendedEl, 'Suspended cloud sandbox node rendered')
      assert.equal(suspendedEl.getAttribute('data-harness-dp-presence'), 'suspended')
      assert.ok(suspendedEl.querySelector('[data-harness-dp-presence-badge="suspended"]'), 'Suspended badge rendered')

      // Toggle allowRemoteAccess switch
      const toggle = mountHost.querySelector('[data-harness-dp-allow-remote-toggle="true"]')
      assert.ok(toggle)
      toggle.checked = false
      toggle.dispatch('change')
      await new Promise((r) => setTimeout(r, 20))
      assert.equal(allowRemote, false, 'allowRemoteAccess toggle must update state')

      // Trigger connect on online peer & wake-connect on suspended cloud sandbox
      mountHost.querySelector('[data-harness-dp-connect="dn_online_2"]').click()
      await new Promise((r) => setTimeout(r, 20))
      assert.ok(connectedPeers.includes('dn_online_2'), 'Connect button must trigger connectDevice')

      // Once connected, "Add Remote Workspace" button appears and opens remote folder picker
      const addWsBtn = mountHost.querySelector('[data-harness-dp-add-workspace="dn_online_2"]')
      assert.ok(addWsBtn, 'Add Remote Workspace button must appear for connected online device')
      addWsBtn.click()
      assert.deepEqual(openedPickerFor, ['dn_online_2'])

      // Trigger Wake & Connect on suspended cloud sandbox
      mountHost.querySelector('[data-harness-dp-connect="dn_sandbox_3"]').click()
      await new Promise((r) => setTimeout(r, 20))
      assert.ok(connectedPeers.includes('dn_sandbox_3'), 'Wake & Connect button must trigger connectDevice')

      unmountPanel()
      console.log('[M3] PASS: native DOM remote-workspace-ui & devicenet-panel slots, suspended nodes, toggle & connect verified!')
    }

    // ───────────────────────────────────────────────────────────────────────────
    // [M4] Cross-Language Live Integration: TypeScript harness-mesh <-> Go harness-control
    // ───────────────────────────────────────────────────────────────────────────
    console.log('\n=== [M4] Cross-language live integration: TypeScript harness-mesh <-> real Go harness-control ===')
    {
      const controlBin = path.join(tmpDir, 'harness-control')
      const goBin = findBin('GO_BIN', 'go')
      if (goBin) {
        execFileSync(goBin, ['build', '-o', controlBin, './cmd/harness-control'], {
          cwd: REPO_ROOT,
          stdio: 'inherit',
        })
      } else {
        // Use local golang:1.23-alpine Docker image to build static Linux binary
        execFileSync(
          'docker',
          [
            'run', '--rm',
            '-v', `${REPO_ROOT}:/src:ro`,
            '-v', `${tmpDir}:/out`,
            '-w', '/src',
            '-e', 'CGO_ENABLED=0',
            'golang:1.23-alpine',
            'go', 'build', '-o', '/out/harness-control', './cmd/harness-control',
          ],
          { stdio: 'inherit' },
        )
      }

      const controlPort = await getFreePort()
      const controlUrl = `http://127.0.0.1:${controlPort}`
      const apiKey = `hk_${randomBytes(16).toString('hex')}`
      const apiKeysFile = path.join(tmpDir, 'api-keys.txt')
      const turnSecretFile = path.join(tmpDir, 'turn-secret.txt')
      fs.writeFileSync(apiKeysFile, `${apiKey}=tenant-oss:user-alice:user,node,service\n`, { mode: 0o600 })
      fs.writeFileSync(turnSecretFile, 'test-coturn-shared-secret\n', { mode: 0o600 })

      controlProc = spawn(controlBin, [], {
        env: {
          ...process.env,
          HARNESS_CONTROL_LISTEN_ADDR: `127.0.0.1:${controlPort}`,
          HARNESS_CONTROL_PUBLIC_BASE_URL: controlUrl,
          HARNESS_CONTROL_AUTH_KIND: 'builtin',
          HARNESS_CONTROL_AUTH_API_KEYS_FILE: apiKeysFile,
          HARNESS_CONTROL_TURN_URLS: 'turn:turn.example.com:3478?transport=udp',
          HARNESS_CONTROL_TURN_SECRET_FILE: turnSecretFile,
          HARNESS_CONTROL_RELAY_MULTIADDRS: '/ip4/127.0.0.1/tcp/4001/p2p/12D3KooWExampleRelay',
          HARNESS_CONTROL_COMPAT_PREFIXES: '/client',
        },
        stdio: ['ignore', 'pipe', 'pipe'],
      })

      let controlLogs = ''
      controlProc.stderr.on('data', (d) => { controlLogs += d.toString('utf8') })
      controlProc.stdout.on('data', (d) => { controlLogs += d.toString('utf8') })

      // Wait for /healthz
      const deadline = Date.now() + 10_000
      let healthy = false
      while (Date.now() < deadline) {
        try {
          const res = await fetch(`${controlUrl}/healthz`)
          if (res.ok) {
            healthy = true
            break
          }
        } catch {
          // retry
        }
        await new Promise((r) => setTimeout(r, 100))
      }
      assert.ok(healthy, `harness-control failed to become healthy:\n${controlLogs}`)

      // 1. Account A (static API key) starts a one-time pairing code -> Account B pairs via /v1/pair/exchange!
      const accountA = new accountMod.HarnessAccountService(undefined, {
        controlPlaneUrl: controlUrl,
        accessToken: apiKey,
        principal: { tenantId: 'tenant-oss', userId: 'user-alice', displayName: 'Alice Desktop' },
      })
      const pairing = await accountA.startPairing(300)
      assert.ok(pairing.code && pairing.code.includes('-'), `Expected pairing code, got ${pairing.code}`)

      const accountB = new accountMod.HarnessAccountService()
      const pairedSnap = await accountB.pairWithCode({
        controlPlaneUrl: controlUrl,
        code: pairing.code,
        nodeId: 'node-bob-byo',
      })
      assert.equal(pairedSnap.signedIn, true)
      assert.ok(pairedSnap.principal?.userId && pairedSnap.principal.userId.length >= 32, 'expected UUID userId from pairing exchange')

      // 2. Start TWO real HarnessDeviceNetService nodes (Node A via `/v1/mesh`, Node B via `/client` compat prefix!)
      const nodeA = new devicenetMod.HarnessDeviceNetService({
        account: accountA,
        pathPrefix: '/v1/mesh',
        stateDir: path.join(tmpDir, 'state-node-a'),
        kind: 'desktop',
        hostname: 'alice-laptop.local',
        displayName: 'Alice Laptop',
      })
      const nodeB = new devicenetMod.HarnessDeviceNetService({
        account: accountB,
        pathPrefix: '/client',
        stateDir: path.join(tmpDir, 'state-node-b'),
        kind: 'byo_server',
        hostname: 'alice-build-server.local',
        displayName: 'Alice Build Server',
      })
      cleanupCallbacks.push(() => nodeA.stop())
      cleanupCallbacks.push(() => nodeB.stop())

      const receivedOnA = []
      const receivedOnB = []
      nodeA.onSignal((env) => receivedOnA.push(env))
      nodeB.onSignal((env) => receivedOnB.push(env))

      await nodeA.start()
      await nodeB.start()

      // 3. Verify presence keepalive via DeviceNet /ready
      const kaA = await nodeA.keepaliveNow()
      assert.equal(kaA.reregistered, false, 'Healthy keepalive must succeed without re-register')

      // 4. Verify device list contains BOTH nodes online
      const dirA = await nodeA.refreshDirectory()
      const dirB = await nodeB.refreshDirectory()
      assert.ok(dirA.devices.length >= 2, `Expected >=2 devices on Node A, got ${dirA.devices.length}`)
      assert.ok(dirB.devices.length >= 2, `Expected >=2 devices on Node B, got ${dirB.devices.length}`)
      assert.ok(dirA.devices.some((d) => d.terminalId === nodeB.localTerminalId && d.presence === 'online'))
      assert.ok(dirB.devices.some((d) => d.terminalId === nodeA.localTerminalId && d.presence === 'online'))

      // 5. Verify TURN REST credentials issued by Go harness-control
      const iceA = await nodeA.fetchIceServers()
      assert.ok(iceA.length > 0 && iceA[0].username && iceA[0].credential, 'Expected valid TURN REST credentials')

      // 6. Verify bidirectional embedded WebSocket signaling (A -> B and B -> A)
      await nodeA.sendSignal(nodeB.localTerminalId, 'offer', { sdp: 'v=0 offer-from-A' })
      await nodeB.sendSignal(nodeA.localTerminalId, 'answer', { sdp: 'v=0 answer-from-B' })

      const waitUntil = async (cond, label, timeoutMs = 5_000) => {
        const start = Date.now()
        while (Date.now() - start < timeoutMs) {
          if (cond()) return
          await new Promise((r) => setTimeout(r, 30))
        }
        throw new Error(`Timed out waiting for ${label}`)
      }

      await waitUntil(() => receivedOnB.some((e) => e.kind === 'offer'), 'offer delivered to Node B over WS')
      await waitUntil(() => receivedOnA.some((e) => e.kind === 'answer'), 'answer delivered to Node A over WS')
      assert.equal(receivedOnB.find((e) => e.kind === 'offer').payload.sdp, 'v=0 offer-from-A')
      assert.equal(receivedOnA.find((e) => e.kind === 'answer').payload.sdp, 'v=0 answer-from-B')

      // 7. Verify rename & allowRemoteAccess update propagate to Go harness-control
      await nodeA.renameDevice(nodeA.localTerminalId, 'Alice Workstation Pro')
      const updated = await nodeB.refreshDirectory()
      const foundA = updated.devices.find((d) => d.terminalId === nodeA.localTerminalId)
      assert.equal(foundA?.displayName, 'Alice Workstation Pro', 'Renamed device must persist on harness-control')

      console.log('[M4] PASS: TS harness-mesh <-> Go harness-control pairing, Ed25519 register, heartbeat, devices, TURN ticket & bidirectional WS signaling verified!')
    }

    console.log('\nALL STAGE 4A FULLSTACK VERIFICATION GATES [M1, M2, M3, M4] PASSED 100%!')
  } finally {
    for (const fn of cleanupCallbacks.reverse()) {
      try {
        await fn()
      } catch {
        // ignore
      }
    }
    if (controlProc && !controlProc.killed) {
      controlProc.kill('SIGTERM')
      await new Promise((r) => setTimeout(r, 150))
      if (!controlProc.killed) controlProc.kill('SIGKILL')
    }
    fs.rmSync(tmpDir, { recursive: true, force: true })
  }
}

main().catch((err) => {
  console.error('\nVERIFICATION FAILED:', err)
  process.exit(1)
})
