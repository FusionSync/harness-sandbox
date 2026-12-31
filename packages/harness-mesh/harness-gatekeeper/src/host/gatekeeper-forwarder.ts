import http from 'node:http'
import https from 'node:https'
import {
  WsConnectionAclState,
  evaluateWsInboundMessageAcl,
  needsOutboundScrubbing,
  scrubOutboundHeaders,
  scrubOutboundJsonBody,
  scrubWsOutboundMessage,
  type AclPolicyHooks,
  type ScopeCapture,
} from './gatekeeper-acl'
import type { LocalDshAuthResolver } from './gatekeeper-auth'
import type { CallerScope } from './gatekeeper-scope'
import type { CallerContext, LocalDshTarget } from './gatekeeper-types'
import { WS_CLOSED, WS_OPEN, connectRawWebSocket, type RawWebSocket } from './rfc6455-ws'

const MAX_SCRUB_JSON_RESPONSE_BYTES = 32 * 1024 * 1024
export const DEFAULT_UPSTREAM_WS_MAX_QUEUE_BYTES = 16 * 1024 * 1024

const STRIP_INCOMING_HEADERS = new Set([
  'host',
  'origin',
  'cookie',
  'authorization',
  'sec-fetch-site',
  'sec-fetch-mode',
  'sec-fetch-dest',
  'connection',
  'keep-alive',
  'transfer-encoding',
  'upgrade',
  'x-harness-token',
  'x-harness-role',
  'x-harness-user-id',
  'x-harness-peer-id',
  'x-harness-allowed-roots',
  'x-harness-allowed-workspaces',
  'x-harness-allowed-sessions',
  'x-harness-disable-terminal',
  'x-harness-allow-terminal',
  'x-harness-scope',
  'x-harness-scope-signature',
  'x-harness-internal-token',
  'x-dsh-internal-plugin-token',
  'x-dsh-proxy-token',
])

export interface ForwardHttpRequest {
  readonly caller: CallerContext
  readonly method: string
  readonly path: string
  readonly headers: Record<string, string | string[] | undefined>
  readonly bufferedBody?: Buffer
  readonly bodyStream?: AsyncIterable<Uint8Array>
  readonly signal?: AbortSignal
  readonly scope?: CallerScope
  readonly capture?: ScopeCapture
  readonly internalToken?: string
}

export interface ForwardHttpCallbacks {
  onHead(head: {
    status: number
    statusText: string
    headers: Record<string, string | string[]>
    hasBody: boolean
  }): void
  onChunk(chunk: Buffer): void | Promise<void>
  onEnd(): void
  onError(error: Error): void
}

function buildUpstreamHeaders(
  incoming: Record<string, string | string[] | undefined>,
  target: LocalDshTarget,
  overrideContentLength?: number,
  injectedInternalToken?: string,
): Record<string, string | string[]> {
  const out: Record<string, string | string[]> = {}
  for (const [k, v] of Object.entries(incoming)) {
    if (v === undefined) continue
    const lower = k.toLowerCase()
    if (STRIP_INCOMING_HEADERS.has(lower)) continue
    out[lower] = v
  }
  out.host = target.hostHeader
  out.origin = target.origin
  if (target.cookie) {
    out.cookie = target.cookie
  }
  if (injectedInternalToken) {
    out['x-harness-internal-token'] = injectedInternalToken
  }
  if (overrideContentLength !== undefined) {
    out['content-length'] = String(overrideContentLength)
  }
  return out
}

function isJsonContentType(headers: Record<string, string | string[] | undefined>): boolean {
  const ct = headers['content-type']
  const raw = Array.isArray(ct) ? ct[0] : ct
  return typeof raw === 'string' && raw.toLowerCase().includes('application/json')
}

export async function forwardHttpToLocalDsh(
  authResolver: LocalDshAuthResolver,
  req: ForwardHttpRequest,
  callbacks: ForwardHttpCallbacks,
): Promise<void> {
  const executeOnce = async (forceRefreshCookie: boolean): Promise<'ok' | 'retry_auth'> => {
    const target = await authResolver.resolve({ forceRefreshCookie })
    const requestMod = target.protocol === 'https:' ? https : http
    const injectedInternalToken =
      req.caller.role === 'supervisor' && req.caller.transport === 'direct-uds'
        ? req.internalToken
        : undefined
    const upstreamHeaders = buildUpstreamHeaders(
      req.headers,
      target,
      req.bufferedBody !== undefined ? req.bufferedBody.byteLength : undefined,
      injectedInternalToken,
    )

    return await new Promise<'ok' | 'retry_auth'>((resolve, reject) => {
      let finished = false
      const done = (result: 'ok' | 'retry_auth') => {
        if (finished) return
        finished = true
        resolve(result)
      }
      const fail = (err: Error) => {
        if (finished) return
        finished = true
        reject(err)
      }

      const clientReq = requestMod.request(
        {
          hostname: target.hostname,
          port: target.port,
          method: req.method,
          path: req.path,
          headers: upstreamHeaders,
        },
        (res) => {
          const status = res.statusCode ?? 502
          const statusText = res.statusMessage ?? ''

          if (status === 401 && !forceRefreshCookie && !req.bodyStream) {
            res.resume()
            authResolver.invalidateCookie()
            done('retry_auth')
            return
          }

          const scrubbedHeaders = scrubOutboundHeaders(res.headers)
          const shouldScrubJson =
            needsOutboundScrubbing(req.caller)
            && isJsonContentType(scrubbedHeaders)
            && req.method.toUpperCase() !== 'HEAD'

          if (shouldScrubJson) {
            const chunks: Buffer[] = []
            let total = 0
            let overflowed = false
            res.on('data', (chunk: Buffer | string) => {
              if (overflowed) return
              const buf = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk)
              total += buf.byteLength
              if (total > MAX_SCRUB_JSON_RESPONSE_BYTES) {
                overflowed = true
                res.destroy()
                fail(new Error(`Upstream JSON response exceeds ${MAX_SCRUB_JSON_RESPONSE_BYTES} bytes scrub limit`))
                return
              }
              chunks.push(buf)
            })
            res.on('end', () => {
              if (overflowed) return
              const rawText = Buffer.concat(chunks).toString('utf8')
              const scrubbedText = scrubOutboundJsonBody(req.caller, rawText, {
                ...(req.scope ? { scope: req.scope } : {}),
                ...(req.capture ? { capture: req.capture } : {}),
              })
              const bodyBuf = Buffer.from(scrubbedText, 'utf8')
              scrubbedHeaders['content-length'] = String(bodyBuf.byteLength)
              callbacks.onHead({
                status,
                statusText,
                headers: scrubbedHeaders,
                hasBody: bodyBuf.byteLength > 0,
              })
              if (bodyBuf.byteLength > 0) {
                Promise.resolve(callbacks.onChunk(bodyBuf))
                  .then(() => {
                    callbacks.onEnd()
                    done('ok')
                  })
                  .catch((err) => fail(err instanceof Error ? err : new Error(String(err))))
              } else {
                callbacks.onEnd()
                done('ok')
              }
            })
            res.on('error', (err) => fail(err))
            return
          }

          const hasBody = req.method.toUpperCase() !== 'HEAD' && status !== 204 && status !== 304
          callbacks.onHead({
            status,
            statusText,
            headers: scrubbedHeaders,
            hasBody,
          })

          if (!hasBody) {
            res.resume()
            callbacks.onEnd()
            done('ok')
            return
          }

          let pump = Promise.resolve()
          res.on('data', (chunk: Buffer | string) => {
            const buf = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk)
            if (buf.byteLength === 0) return
            res.pause()
            pump = pump
              .then(() => callbacks.onChunk(buf))
              .then(() => {
                if (!res.destroyed) res.resume()
              })
              .catch((err) => {
                res.destroy()
                fail(err instanceof Error ? err : new Error(String(err)))
              })
          })
          res.on('end', () => {
            pump
              .then(() => {
                callbacks.onEnd()
                done('ok')
              })
              .catch((err) => fail(err instanceof Error ? err : new Error(String(err))))
          })
          res.on('error', (err) => fail(err))
        },
      )

      const onAbort = () => {
        clientReq.destroy(new Error('HTTP forward aborted'))
      }
      if (req.signal) {
        if (req.signal.aborted) {
          onAbort()
          return
        }
        req.signal.addEventListener('abort', onAbort, { once: true })
      }

      clientReq.on('error', (err) => {
        req.signal?.removeEventListener('abort', onAbort)
        fail(err)
      })
      clientReq.on('close', () => {
        req.signal?.removeEventListener('abort', onAbort)
      })

      if (req.bufferedBody !== undefined) {
        clientReq.end(req.bufferedBody)
      } else if (req.bodyStream) {
        void (async () => {
          try {
            for await (const chunk of req.bodyStream!) {
              if (clientReq.destroyed) return
              if (chunk.byteLength === 0) continue
              if (!clientReq.write(chunk)) {
                await new Promise<void>((resDrain) => {
                  const settle = () => {
                    clientReq.off('drain', settle)
                    clientReq.off('close', settle)
                    resDrain()
                  }
                  clientReq.once('drain', settle)
                  clientReq.once('close', settle)
                })
              }
            }
            if (!clientReq.destroyed) clientReq.end()
          } catch (err) {
            clientReq.destroy(err instanceof Error ? err : new Error(String(err)))
          }
        })()
      } else {
        clientReq.end()
      }
    })
  }

  try {
    const first = await executeOnce(false)
    if (first === 'retry_auth') {
      await executeOnce(true)
    }
  } catch (err) {
    callbacks.onError(err instanceof Error ? err : new Error(String(err)))
  }
}

export interface UpstreamWsBridge {
  sendText(text: string): void
  sendBinary(data: Buffer | Uint8Array): void
  ping(data?: Buffer | Uint8Array): void
  pong(data?: Buffer | Uint8Array): void
  close(code?: number, reason?: string): void
}

export interface OpenUpstreamWsCallbacks {
  onOpen(protocol?: string): void
  onText(text: string): void | Promise<void>
  onBinary(data: Buffer): void | Promise<void>
  onPing?(data: Buffer): void
  onPong?(data: Buffer): void
  onClose(code: number, reason: string): void
  onError(status: number, message: string): void
}

export async function openUpstreamWsBridge(
  authResolver: LocalDshAuthResolver,
  params: {
    caller: CallerContext
    path: string
    protocols?: string[]
    scope?: CallerScope
    hooks?: AclPolicyHooks
    maxOutboundQueueBytes?: number
  },
  callbacks: OpenUpstreamWsCallbacks,
): Promise<UpstreamWsBridge | null> {
  const wsPathname = new URL(params.path, 'http://gatekeeper.local').pathname
  const aclConnection = new WsConnectionAclState()
  const aclOptions = {
    ...(params.scope ? { scope: params.scope } : {}),
    ...(params.hooks ? { hooks: params.hooks } : {}),
    connection: aclConnection,
  }

  const connectOnce = async (forceRefreshCookie: boolean): Promise<RawWebSocket | 'retry_auth'> => {
    const target = await authResolver.resolve({ forceRefreshCookie })
    const wsScheme = target.protocol === 'https:' ? 'wss:' : 'ws:'
    const wsUrl = `${wsScheme}//${target.hostHeader}${params.path}`
    const headers: Record<string, string> = {
      host: target.hostHeader,
      origin: target.origin,
    }
    if (target.cookie) {
      headers.cookie = target.cookie
    }

    try {
      return await connectRawWebSocket({
        url: wsUrl,
        headers,
        protocols: params.protocols,
      })
    } catch (err) {
      const status = typeof (err as { status?: unknown })?.status === 'number'
        ? (err as { status: number }).status
        : 502
      if (status === 401 && !forceRefreshCookie) {
        authResolver.invalidateCookie()
        return 'retry_auth'
      }
      throw err
    }
  }

  let ws: RawWebSocket
  try {
    const first = await connectOnce(false)
    if (first === 'retry_auth') {
      const second = await connectOnce(true)
      if (second === 'retry_auth') {
        callbacks.onError(401, 'Upstream DSH WebSocket authentication failed')
        return null
      }
      ws = second
    } else {
      ws = first
    }
  } catch (err) {
    const status = typeof (err as { status?: unknown })?.status === 'number'
      ? (err as { status: number }).status
      : 502
    callbacks.onError(status, err instanceof Error ? err.message : String(err))
    return null
  }

  type QueuedOutboundFrame =
    | { readonly kind: 'text'; readonly data: string; readonly bytes: number }
    | { readonly kind: 'binary'; readonly data: Buffer; readonly bytes: number }

  const maxQueueBytes = params.maxOutboundQueueBytes ?? DEFAULT_UPSTREAM_WS_MAX_QUEUE_BYTES
  const outboundQueue: QueuedOutboundFrame[] = []
  let outboundQueueHead = 0
  let queuedBytes = 0
  let drainingQueue = false
  let upstreamClosePending: { readonly code: number; readonly reason: string } | null = null
  let closed = false

  const resetQueue = () => {
    outboundQueue.length = 0
    outboundQueueHead = 0
    queuedBytes = 0
  }
  const emitClose = (code: number, reason: string) => {
    if (closed) return
    closed = true
    resetQueue()
    callbacks.onClose(code, reason)
  }

  const failQueueOverflow = (attemptedBytes: number) => {
    if (closed) return
    const totalBytes = queuedBytes + attemptedBytes
    resetQueue()
    try {
      if (ws.readyState === WS_OPEN) {
        ws.close(1009, 'Outbound message queue overflow')
      }
    } catch {
      ws.terminate()
    }
    const killTimer = setTimeout(() => {
      try {
        if (ws.readyState !== WS_CLOSED) ws.terminate()
      } catch {
        // ignore
      }
    }, 25)
    killTimer.unref?.()
    emitClose(1009, `Upstream WebSocket outbound queue exceeded ${maxQueueBytes} bytes (${totalBytes} bytes)`)
  }

  const invokeDownstream = (frame: QueuedOutboundFrame): void | Promise<void> => {
    return frame.kind === 'text' ? callbacks.onText(frame.data) : callbacks.onBinary(frame.data)
  }

  // Application-layer bounded queue keeps socket readable so WS Ping/Pong heartbeats never stall.
  const pumpOutboundQueue = async (initialPromise: Promise<void>): Promise<void> => {
    try {
      await initialPromise.catch(() => undefined)
      while (!closed && outboundQueueHead < outboundQueue.length) {
        const next = outboundQueue[outboundQueueHead]!
        outboundQueueHead += 1
        queuedBytes = Math.max(0, queuedBytes - next.bytes)
        if (outboundQueueHead > 64 && outboundQueueHead * 2 >= outboundQueue.length) {
          outboundQueue.splice(0, outboundQueueHead)
          outboundQueueHead = 0
        }
        const res = invokeDownstream(next)
        if (res && typeof (res as Promise<void>).then === 'function') {
          await (res as Promise<void>).catch(() => undefined)
        }
      }
    } finally {
      if (outboundQueueHead >= outboundQueue.length) {
        resetQueue()
      }
      drainingQueue = false
      if (!closed && upstreamClosePending && outboundQueueHead >= outboundQueue.length) {
        const pending = upstreamClosePending
        upstreamClosePending = null
        emitClose(pending.code, pending.reason)
      }
    }
  }

  const enqueueOrDeliver = (frame: QueuedOutboundFrame) => {
    if (closed) return
    if (!drainingQueue && outboundQueueHead >= outboundQueue.length) {
      const result = invokeDownstream(frame)
      if (result && typeof (result as Promise<void>).then === 'function') {
        drainingQueue = true
        void pumpOutboundQueue(result as Promise<void>)
      }
      return
    }
    if (queuedBytes + frame.bytes > maxQueueBytes) {
      failQueueOverflow(frame.bytes)
      return
    }
    outboundQueue.push(frame)
    queuedBytes += frame.bytes
  }

  ws.on('message', (raw: Buffer, isBinary: boolean) => {
    if (closed) return
    if (isBinary) {
      enqueueOrDeliver({ kind: 'binary', data: raw, bytes: raw.byteLength })
      return
    }
    const text = raw.toString('utf8')
    const scrubbed = scrubWsOutboundMessage(params.caller, text, aclOptions)
    if (scrubbed === null) return
    enqueueOrDeliver({ kind: 'text', data: scrubbed, bytes: Buffer.byteLength(scrubbed, 'utf8') })
  })

  ws.on('ping', (data: Buffer) => {
    if (closed) return
    callbacks.onPing?.(data)
  })
  ws.on('pong', (data: Buffer) => {
    if (closed) return
    callbacks.onPong?.(data)
  })
  ws.on('close', (code: number, reasonBuf: Buffer) => {
    const closeCode = code || 1000
    const closeReason = reasonBuf ? reasonBuf.toString('utf8') : ''
    if (drainingQueue && outboundQueueHead < outboundQueue.length && !closed) {
      upstreamClosePending = { code: closeCode, reason: closeReason }
      return
    }
    emitClose(closeCode, closeReason)
  })
  ws.on('error', (err: Error) => {
    emitClose(1011, err.message)
  })

  callbacks.onOpen(ws.protocol || undefined)

  return {
    sendText(text: string) {
      if (closed || ws.readyState !== WS_OPEN) return
      const verdict = evaluateWsInboundMessageAcl(params.caller, wsPathname, text, aclOptions)
      if (!verdict.allowed) {
        if (verdict.errorFrameJson) {
          void callbacks.onText(verdict.errorFrameJson)
        }
        return
      }
      ws.send(text, { binary: false })
    },
    sendBinary(data: Buffer | Uint8Array) {
      if (closed || ws.readyState !== WS_OPEN) return
      ws.send(data, { binary: true })
    },
    ping(data?: Buffer | Uint8Array) {
      if (closed || ws.readyState !== WS_OPEN) return
      ws.ping(data)
    },
    pong(data?: Buffer | Uint8Array) {
      if (closed || ws.readyState !== WS_OPEN) return
      ws.pong(data)
    },
    close(code = 1000, reason = '') {
      if (closed) return
      closed = true
      resetQueue()
      try {
        if (ws.readyState === WS_OPEN) {
          ws.close(code, reason)
        }
      } catch {
        ws.terminate()
      }
    },
  }
}
