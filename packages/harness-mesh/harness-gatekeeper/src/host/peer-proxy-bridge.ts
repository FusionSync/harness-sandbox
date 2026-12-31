import type http from 'node:http'
import type { Duplex } from 'node:stream'
import { parseSafeRequestUrl, scrubOutboundHeaders } from './gatekeeper-acl'
import {
  NOOP_LOGGER,
  type GatekeeperConnectionLike,
  type GatekeeperLogger,
  type GatekeeperUpgradeRoute,
  type GatekeeperWebRoute,
  type GatekeeperWebServerLike,
} from './gatekeeper-types'
import { WS_OPEN, acceptWebSocketUpgrade, type RawWebSocket } from './rfc6455-ws'
import { V2PeerClientPool, V2PeerUnavailableError } from './v2-peer-client-pool'

const PEER_ROUTE_PREFIX = '/_peer'
const REMOTE_SESSION_PREFIX = 'ac~'
const BROWSER_WS_HIGH_WATER_BYTES = 1024 * 1024

const STRIP_PROXY_REQ_HEADERS = new Set([
  'host',
  'origin',
  'cookie',
  'authorization',
  'connection',
  'keep-alive',
  'transfer-encoding',
  'upgrade',
  'sec-fetch-site',
  'sec-fetch-mode',
  'sec-fetch-dest',
])

export interface ParsedPeerRoute {
  readonly envId: string
  readonly subPathWithQuery: string
  readonly subPathname: string
}

export function parseRemoteSessionPrefix(value: string): { envId: string; rawSessionId: string } | undefined {
  if (!value.startsWith(REMOTE_SESSION_PREFIX)) return undefined
  const rest = value.slice(REMOTE_SESSION_PREFIX.length)
  const sep = rest.indexOf('~')
  if (sep <= 0 || sep === rest.length - 1) return undefined
  return { envId: rest.slice(0, sep), rawSessionId: rest.slice(sep + 1) }
}

export function parsePeerProxyRoute(
  rawUrl: string,
  mode: 'http' | 'ws',
): { ok: true; route: ParsedPeerRoute } | { ok: false; status: number; code: string; message: string } {
  if (!rawUrl || !rawUrl.startsWith(`${PEER_ROUTE_PREFIX}/`)) {
    return { ok: false, status: 404, code: 'peer-proxy/not-found', message: 'Not a /_peer route' }
  }
  const qIdx = rawUrl.indexOf('?')
  const rawPathname = qIdx >= 0 ? rawUrl.slice(0, qIdx) : rawUrl
  const rawSearch = qIdx >= 0 ? rawUrl.slice(qIdx) : ''

  const afterPrefix = rawPathname.slice(`${PEER_ROUTE_PREFIX}/`.length)
  const slashIdx = afterPrefix.indexOf('/')
  const rawEnvId = slashIdx >= 0 ? afterPrefix.slice(0, slashIdx) : afterPrefix
  const rawSubPath = slashIdx >= 0 ? afterPrefix.slice(slashIdx) : '/'

  let envId: string
  try {
    envId = decodeURIComponent(rawEnvId).trim()
  } catch {
    return { ok: false, status: 400, code: 'peer-proxy/invalid-env-id', message: 'Malformed envId encoding' }
  }
  if (!envId || envId === '.' || envId === '..' || envId.includes('/') || envId.includes('\\') || envId.includes('\0')) {
    return { ok: false, status: 400, code: 'peer-proxy/invalid-env-id', message: 'Invalid peer envId' }
  }

  const subPathWithQuery = `${rawSubPath}${rawSearch}`
  const parsedSub = parseSafeRequestUrl(subPathWithQuery)
  if (!parsedSub.ok) {
    return { ok: false, status: 400, code: 'peer-proxy/invalid-path', message: parsedSub.reason }
  }

  const subPathname = parsedSub.pathname
  if (mode === 'http') {
    const allowed =
      subPathname === '/api'
      || subPathname.startsWith('/api/')
      || subPathname === '/sidebar'
      || subPathname.startsWith('/sidebar/')
    if (!allowed) {
      return {
        ok: false,
        status: 403,
        code: 'peer-proxy/route-not-allowed',
        message: `Peer HTTP route "${subPathname}" is not allowed`,
      }
    }
  } else {
    const allowedWs =
      subPathname === '/api/remote.mux'
      || subPathname.startsWith('/sidebar/ws/')
    if (!allowedWs) {
      return {
        ok: false,
        status: 403,
        code: 'peer-proxy/ws-route-not-allowed',
        message: `Peer WebSocket route "${subPathname}" is not allowed`,
      }
    }
  }

  return {
    ok: true,
    route: {
      envId,
      subPathWithQuery,
      subPathname,
    },
  }
}

function sanitizeIncomingHeaders(headers: http.IncomingHttpHeaders): Record<string, string | string[]> {
  const out: Record<string, string | string[]> = {}
  for (const [key, val] of Object.entries(headers)) {
    if (val === undefined) continue
    const lower = key.toLowerCase()
    if (STRIP_PROXY_REQ_HEADERS.has(lower)) continue
    out[lower] = val
  }
  return out
}

function writeJsonResponse(
  res: http.ServerResponse,
  status: number,
  code: string,
  message: string,
): void {
  if (res.headersSent || res.destroyed) return
  const body = Buffer.from(JSON.stringify({ ok: false, error: { code, message } }), 'utf8')
  res.writeHead(status, {
    'content-type': 'application/json; charset=utf-8',
    'content-length': String(body.byteLength),
    'cache-control': 'no-store',
  })
  res.end(body)
}

function rejectUpgradeSocket(socket: Duplex, status: number, message: string): void {
  const statusText = status === 401
    ? 'Unauthorized'
    : (status === 403
        ? 'Forbidden'
        : (status === 404
            ? 'Not Found'
            : (status === 503
                ? 'Service Unavailable'
                : (status === 504 ? 'Gateway Timeout' : 'Bad Gateway'))))
  const body = `${message}\n`
  try {
    socket.write(
      `HTTP/1.1 ${status} ${statusText}\r\n`
      + 'Content-Type: text/plain; charset=utf-8\r\n'
      + `Content-Length: ${Buffer.byteLength(body)}\r\n`
      + 'Connection: close\r\n\r\n'
      + body,
    )
  } catch {
    // ignore
  }
  socket.destroy()
}

export interface PeerProxyBridgeOptions {
  readonly pool: V2PeerClientPool
  readonly webServer?: GatekeeperWebServerLike
  readonly connection?: GatekeeperConnectionLike
  readonly acquireTimeoutMs?: number
  readonly logger?: GatekeeperLogger
}

/**
 * Caller-host same-origin loopback proxy bridge:
 *   `/_peer/<envId>/api/*`             -> v2 Chan 2 -> Peer Gatekeeper -> Peer DSH `/api/*`
 *   `WS /_peer/<envId>/api/remote.mux` -> v2 Chan 2 -> Peer Gatekeeper -> Peer DSH `/api/remote.mux`
 *   `/_peer/<envId>/sidebar/*`         -> v2 Chan 2 -> Peer Gatekeeper -> Peer DSH `/sidebar/*`
 *   `WS /_peer/<envId>/sidebar/ws/*`   -> v2 Chan 2 -> Peer Gatekeeper -> Peer DSH `/sidebar/ws/*`
 */
export class PeerProxyBridge {
  private readonly pool: V2PeerClientPool
  private readonly webServer?: GatekeeperWebServerLike
  private readonly connection?: GatekeeperConnectionLike
  private readonly acquireTimeoutMs?: number
  private readonly logger: GatekeeperLogger
  private readonly activeBrowserWs = new Map<string, Set<RawWebSocket>>()
  private readonly disposers: Array<() => void> = []
  private mounted = false

  constructor(options: PeerProxyBridgeOptions) {
    this.pool = options.pool
    this.webServer = options.webServer
    this.connection = options.connection
    this.acquireTimeoutMs = options.acquireTimeoutMs
    this.logger = options.logger ?? NOOP_LOGGER
  }

  checkLocalAuth(req: http.IncomingMessage): { ok: true } | { ok: false; status: number } {
    const conn = this.connection
    if (!conn) return { ok: false, status: 403 }
    if (typeof conn.admit === 'function') {
      const admission = conn.admit(req)
      if ('rejection' in admission) return { ok: false, status: admission.rejection }
      return { ok: true }
    }
    if (typeof conn.requestRejection === 'function') {
      const rejection = conn.requestRejection(req)
      if (rejection !== undefined) return { ok: false, status: rejection }
      return { ok: true }
    }
    return { ok: false, status: 403 }
  }

  mount(): () => void {
    if (this.mounted) return () => this.dispose()
    this.mounted = true

    this.disposers.push(
      this.pool.onPeerEvicted((envId, reason) => {
        const sockets = this.activeBrowserWs.get(envId)
        if (!sockets) return
        this.activeBrowserWs.delete(envId)
        for (const ws of [...sockets]) {
          try {
            if (ws.readyState === WS_OPEN) ws.close(1001, reason.slice(0, 120))
          } catch {
            ws.terminate()
          }
        }
      }),
    )

    if (this.webServer && typeof this.webServer.register === 'function') {
      const httpRoute: GatekeeperWebRoute = {
        kind: 'prefix',
        path: PEER_ROUTE_PREFIX,
        handler: (req, res) => this.handleHttp(req, res),
      }
      this.disposers.push(this.webServer.register(httpRoute))
    }

    if (this.webServer?.upgrades instanceof Map) {
      const upgradesMap = this.webServer.upgrades
      const origGet = upgradesMap.get.bind(upgradesMap)
      const wrappedGet = (key: string): GatekeeperUpgradeRoute | undefined => {
        const exact = origGet(key)
        if (exact !== undefined) return exact
        if (typeof key === 'string' && key.startsWith(`${PEER_ROUTE_PREFIX}/`)) {
          return {
            path: key,
            handler: (req, socket, head) => this.handleUpgrade(req, socket, head),
          }
        }
        return undefined
      }
      upgradesMap.get = wrappedGet
      this.disposers.push(() => {
        if (upgradesMap.get === wrappedGet) {
          upgradesMap.get = origGet
        }
      })
    }

    const nativeMatch = this.webServer?.match
    if (this.webServer && typeof nativeMatch === 'function') {
      const wsServer = this.webServer
      const origMatch = nativeMatch.bind(wsServer)
      const wrappedMatch = (pathname: string): unknown => {
        const matched = origMatch(pathname)
        if (
          pathname !== '/sidebar/file'
          && pathname !== '/sidebar/archive'
          && !pathname.startsWith('/sidebar/html/')
        ) {
          return matched
        }
        return {
          kind: 'prefix',
          path: pathname,
          handler: async (req: http.IncomingMessage, res: http.ServerResponse) => {
            const rewritten = this.tryRewriteDirectSidebarSubresource(req.url ?? '/')
            if (rewritten && this.pool.isPeerV2Supported(rewritten.envId)) {
              await this.forwardHttpToPeer(req, res, rewritten.envId, rewritten.subPathWithQuery)
              return
            }
            if (!matched) {
              res.writeHead(404)
              res.end()
              return
            }
            if (typeof matched === 'function') {
              await (matched as (r: http.IncomingMessage, s: http.ServerResponse) => unknown)(req, res)
            } else if (typeof matched === 'object' && matched !== null && 'handler' in matched) {
              await (matched as GatekeeperWebRoute).handler(req, res)
            } else {
              res.writeHead(404)
              res.end()
            }
          },
        }
      }
      wsServer.match = wrappedMatch
      this.disposers.push(() => {
        if (wsServer.match === wrappedMatch) {
          wsServer.match = origMatch
        }
      })
    }

    if (this.connection?.fetch && typeof this.connection.fetch.register === 'function') {
      this.disposers.push(
        this.connection.fetch.register({
          path: '/api/harness-gatekeeper/capabilities',
          methods: ['GET'],
          requestBody: 'buffered',
          fetch: () => Response.json({
            ok: true,
            peers: this.pool.getCapabilitiesMap(),
          }, {
            headers: { 'cache-control': 'no-store' },
          }),
        }),
      )
      this.disposers.push(
        this.connection.fetch.register({
          path: '/api/harness-gatekeeper/probe',
          methods: ['POST'],
          requestBody: 'buffered',
          fetch: async (request) => {
            let body: { deviceNetId?: unknown; force?: unknown }
            try {
              body = await request.json() as { deviceNetId?: unknown; force?: unknown }
            } catch {
              return Response.json({ ok: false, error: 'Invalid JSON body' }, { status: 400 })
            }
            const deviceNetId = typeof body?.deviceNetId === 'string' ? body.deviceNetId.trim() : ''
            if (!deviceNetId || deviceNetId.length > 512) {
              return Response.json({ ok: false, error: 'deviceNetId is required' }, { status: 400 })
            }
            const cap = await this.pool.probePeerV2(deviceNetId, { force: body.force === true })
            return Response.json({ ok: true, ...cap }, {
              headers: { 'cache-control': 'no-store' },
            })
          },
        }),
      )
    }

    return () => this.dispose()
  }

  async handleHttp(req: http.IncomingMessage, res: http.ServerResponse): Promise<void> {
    const auth = this.checkLocalAuth(req)
    if (!auth.ok) {
      writeJsonResponse(
        res,
        auth.status,
        auth.status === 401 ? 'peer-proxy/unauthorized' : 'peer-proxy/forbidden',
        auth.status === 401 ? 'Local DSH authentication required' : 'Forbidden host/origin',
      )
      return
    }

    const parsed = parsePeerProxyRoute(req.url ?? '/', 'http')
    if (!parsed.ok) {
      writeJsonResponse(res, parsed.status, parsed.code, parsed.message)
      return
    }

    await this.forwardHttpToPeer(req, res, parsed.route.envId, parsed.route.subPathWithQuery)
  }

  async handleUpgrade(req: http.IncomingMessage, socket: Duplex, head: Buffer): Promise<void> {
    const auth = this.checkLocalAuth(req)
    if (!auth.ok) {
      rejectUpgradeSocket(
        socket,
        auth.status,
        auth.status === 401 ? 'Local DSH authentication required' : 'Forbidden host/origin',
      )
      return
    }

    const parsed = parsePeerProxyRoute(req.url ?? '/', 'ws')
    if (!parsed.ok) {
      rejectUpgradeSocket(socket, parsed.status, parsed.message)
      return
    }

    const { envId, subPathWithQuery } = parsed.route
    const rawProtocols = req.headers['sec-websocket-protocol']
    const protocols = typeof rawProtocols === 'string' && rawProtocols.trim()
      ? rawProtocols.split(',').map((p) => p.trim()).filter(Boolean)
      : undefined

    const upgradeAbort = new AbortController()
    const onSocketClosed = () => {
      upgradeAbort.abort(new Error('downstream upgrade socket closed'))
    }
    socket.once('close', onSocketClosed)

    let client
    try {
      client = await this.pool.acquire(envId, {
        ...(this.acquireTimeoutMs !== undefined ? { timeoutMs: this.acquireTimeoutMs } : {}),
        signal: upgradeAbort.signal,
      })
    } catch (err) {
      socket.off('close', onSocketClosed)
      if (socket.destroyed) return
      const status = err instanceof V2PeerUnavailableError ? err.status : 502
      rejectUpgradeSocket(socket, status, err instanceof Error ? err.message : String(err))
      return
    }
    socket.off('close', onSocketClosed)

    let v2Ws
    try {
      v2Ws = await client.openWebSocket({
        path: subPathWithQuery,
        protocols,
      })
    } catch (err) {
      const status = typeof (err as { status?: unknown })?.status === 'number'
        ? (err as { status: number }).status
        : 502
      rejectUpgradeSocket(socket, status, err instanceof Error ? err.message : String(err))
      return
    }

    if (socket.destroyed) {
      v2Ws.close(1001, 'client_socket_destroyed')
      return
    }

    const ws = acceptWebSocketUpgrade(req, socket, head, { protocol: v2Ws.protocol })
    if (!ws) {
      v2Ws.close(1002, 'bad_upgrade')
      return
    }

    let bucket = this.activeBrowserWs.get(envId)
    if (!bucket) {
      bucket = new Set()
      this.activeBrowserWs.set(envId, bucket)
    }
    bucket.add(ws)

    let closed = false
    const cleanup = () => {
      if (closed) return
      closed = true
      bucket?.delete(ws)
      if (bucket && bucket.size === 0 && this.activeBrowserWs.get(envId) === bucket) {
        this.activeBrowserWs.delete(envId)
      }
    }

    const offMsg = v2Ws.onMessage((msg) => {
      if (closed || ws.readyState !== WS_OPEN) return
      try {
        ws.send(msg.data, { binary: msg.type === 'binary' })
      } catch (err) {
        this.logger.warn('peer-proxy: failed to forward v2 WS frame to browser', {
          envId,
          error: err instanceof Error ? err.message : String(err),
        })
      }
    })

    const offClose = v2Ws.onClose((info) => {
      cleanup()
      offMsg()
      if (ws.readyState === WS_OPEN) {
        try {
          ws.close(info.code, (info.reason || '').slice(0, 120))
        } catch {
          ws.terminate()
        }
      }
    })

    ws.on('message', (raw: Buffer, isBinary: boolean) => {
      if (closed || v2Ws.isClosed) return
      try {
        if (isBinary) {
          v2Ws.sendBinary(raw)
        } else {
          v2Ws.sendText(raw.toString('utf8'))
        }
        if (client.session.scheduler.streamQueuedBytes(v2Ws.streamId) >= BROWSER_WS_HIGH_WATER_BYTES) {
          ws.pause()
          void v2Ws.waitWritable().then((writable) => {
            if (closed) return
            if (!writable) {
              ws.close(1011, 'v2_stream_unwritable')
              return
            }
            ws.resume()
          })
        }
      } catch (err) {
        this.logger.warn('peer-proxy: failed to forward browser WS frame to v2', {
          envId,
          error: err instanceof Error ? err.message : String(err),
        })
        ws.close(1011, 'v2_send_failed')
      }
    })

    ws.on('close', (code: number, reasonBuf: Buffer) => {
      cleanup()
      offMsg()
      offClose()
      if (!v2Ws.isClosed) {
        v2Ws.close(code || 1000, reasonBuf ? reasonBuf.toString('utf8') : '')
      }
    })

    ws.on('error', () => {
      cleanup()
      offMsg()
      offClose()
      if (!v2Ws.isClosed) {
        v2Ws.close(1011, 'browser_ws_error')
      }
    })
  }

  private tryRewriteDirectSidebarSubresource(rawUrl: string): { envId: string; subPathWithQuery: string } | undefined {
    try {
      const url = new URL(rawUrl, 'http://peer-proxy.local')
      if (url.pathname === '/sidebar/file' || url.pathname === '/sidebar/archive') {
        const sid = url.searchParams.get('sessionId') ?? ''
        const parts = parseRemoteSessionPrefix(sid)
        if (!parts) return undefined
        url.searchParams.set('sessionId', parts.rawSessionId)
        return {
          envId: parts.envId,
          subPathWithQuery: `${url.pathname}${url.search}`,
        }
      }
      if (url.pathname.startsWith('/sidebar/html/')) {
        const rest = url.pathname.slice('/sidebar/html/'.length)
        const slashIdx = rest.indexOf('/')
        if (slashIdx <= 0) return undefined
        const encodedSid = rest.slice(0, slashIdx)
        const decodedSid = decodeURIComponent(encodedSid)
        const parts = parseRemoteSessionPrefix(decodedSid)
        if (!parts) return undefined
        const tail = rest.slice(slashIdx)
        return {
          envId: parts.envId,
          subPathWithQuery: `/sidebar/html/${encodeURIComponent(parts.rawSessionId)}${tail}${url.search}`,
        }
      }
      return undefined
    } catch {
      return undefined
    }
  }

  private async forwardHttpToPeer(
    req: http.IncomingMessage,
    res: http.ServerResponse,
    envId: string,
    subPathWithQuery: string,
  ): Promise<void> {
    const auth = this.checkLocalAuth(req)
    if (!auth.ok) {
      writeJsonResponse(
        res,
        auth.status,
        auth.status === 401 ? 'peer-proxy/unauthorized' : 'peer-proxy/forbidden',
        auth.status === 401 ? 'Local DSH authentication required' : 'Forbidden host/origin',
      )
      return
    }

    const abort = new AbortController()
    const onDownstreamClose = () => {
      if (!res.writableEnded) abort.abort(new Error('downstream client disconnected'))
    }
    res.once('close', onDownstreamClose)

    let client
    try {
      client = await this.pool.acquire(envId, {
        ...(this.acquireTimeoutMs !== undefined ? { timeoutMs: this.acquireTimeoutMs } : {}),
        signal: abort.signal,
      })
    } catch (err) {
      res.off('close', onDownstreamClose)
      if (abort.signal.aborted && (res.destroyed || res.writableEnded)) return
      const status = err instanceof V2PeerUnavailableError ? err.status : 502
      const code = err instanceof V2PeerUnavailableError ? err.code : 'peer-proxy/upstream-error'
      writeJsonResponse(res, status, code, err instanceof Error ? err.message : String(err))
      return
    }

    const method = (req.method ?? 'GET').toUpperCase()
    const hasBody = method !== 'GET' && method !== 'HEAD' && method !== 'OPTIONS'
    const headers = sanitizeIncomingHeaders(req.headers)

    try {
      const streamRes = await client.requestStream({
        method,
        path: subPathWithQuery,
        headers,
        ...(hasBody ? { body: req } : {}),
        signal: abort.signal,
      })

      if (res.destroyed || res.writableEnded) return
      const outHeaders = scrubOutboundHeaders(streamRes.headers)
      res.writeHead(streamRes.status, streamRes.statusText || undefined, outHeaders)

      if (method === 'HEAD' || streamRes.status === 204 || streamRes.status === 304) {
        res.end()
        return
      }

      for await (const chunk of streamRes.chunks) {
        if (res.destroyed || res.writableEnded) break
        if (chunk.byteLength === 0) continue
        if (!res.write(chunk)) {
          await new Promise<void>((resolve) => {
            const done = () => {
              res.off('drain', done)
              res.off('close', done)
              resolve()
            }
            res.once('drain', done)
            res.once('close', done)
          })
        }
      }
      if (!res.destroyed && !res.writableEnded) {
        res.end()
      }
    } catch (err) {
      if (abort.signal.aborted) return
      if (!res.headersSent && !res.destroyed) {
        writeJsonResponse(
          res,
          502,
          'peer-proxy/upstream-error',
          err instanceof Error ? err.message : String(err),
        )
      } else if (!res.destroyed) {
        res.destroy(err instanceof Error ? err : new Error(String(err)))
      }
    } finally {
      res.off('close', onDownstreamClose)
    }
  }

  dispose(): void {
    for (const dispose of this.disposers.splice(0)) {
      try {
        dispose()
      } catch {
        // ignore
      }
    }
    for (const [, bucket] of this.activeBrowserWs) {
      for (const ws of bucket) {
        try {
          ws.close(1001, 'peer_proxy_disposed')
        } catch {
          ws.terminate()
        }
      }
    }
    this.activeBrowserWs.clear()
    this.mounted = false
  }
}
