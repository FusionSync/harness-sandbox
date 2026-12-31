import {
  V2Channel,
  V2Flags,
  V2MsgType,
  V2_DEFAULT_STREAM_HIGH_WATER_BYTES,
  V2_PROTOCOL_ID,
  decodeJsonPayload,
  encodeJsonPayload,
  resolveNegotiatedProtocols,
  type V2Frame,
  type V2HttpReqHeadPayload,
  type V2HttpResHeadPayload,
  type V2WsClosePayload,
  type V2WsOpenAckPayload,
  type V2WsOpenPayload,
} from '../shared/v2-protocol'
import {
  V2MuxSession,
  V2SessionRegistry,
  type V2AcceptResult,
  type V2ByteStream,
  type V2CallerIdentity,
} from '../shared/v2-session'
import { resolveDeviceNetCaller } from './gatekeeper-auth'
import type { GatekeeperCore } from './gatekeeper-core'
import type { UpstreamWsBridge } from './gatekeeper-forwarder'
import type {
  CallerContext,
  DNChannelContextLike,
  DNChannelLike,
  DisposeFn,
  GatekeeperNetworkLike,
} from './gatekeeper-types'

interface ActiveHttpUploadStream {
  readonly chunks: Uint8Array[]
  readonly waiters: Array<(chunk: Uint8Array | null) => void>
  ended: boolean
  error?: Error
  readonly abort: AbortController
}

interface ActiveHttpRequest {
  readonly abort: AbortController
  finished: boolean
}

interface PendingWsOpen {
  cancelled: boolean
  reason?: string
}

export class V2GatekeeperSessionHandler {
  private readonly session: V2MuxSession
  private readonly caller: CallerContext
  private readonly gatekeeper: GatekeeperCore
  private readonly httpStreams = new Map<number, ActiveHttpUploadStream>()
  private readonly httpRequests = new Map<number, ActiveHttpRequest>()
  private readonly wsBridges = new Map<number, UpstreamWsBridge>()
  private readonly pendingWsOpens = new Map<number, PendingWsOpen>()

  constructor(session: V2MuxSession, caller: CallerContext, gatekeeper: GatekeeperCore) {
    this.session = session
    this.caller = caller
    this.gatekeeper = gatekeeper

    this.session.onFrame((frame) => this.handleFrameSafely(frame))
    this.session.onClose(() => this.cleanupAllStreams())
  }

  get activeWsCount(): number {
    return this.wsBridges.size
  }

  get activeHttpCount(): number {
    return this.httpRequests.size
  }

  private cleanupAllStreams(): void {
    for (const [, httpStream] of this.httpStreams) {
      httpStream.ended = true
      httpStream.abort.abort(new Error('v2 session closed'))
      while (httpStream.waiters.length > 0) {
        httpStream.waiters.shift()!(null)
      }
    }
    this.httpStreams.clear()

    for (const [, request] of this.httpRequests) {
      request.finished = true
      request.abort.abort(new Error('v2 session closed'))
    }
    this.httpRequests.clear()

    for (const [, pending] of this.pendingWsOpens) {
      pending.cancelled = true
      pending.reason = 'v2 session closed'
    }

    for (const [, ws] of this.wsBridges) {
      ws.close(1001, 'v2 session closed')
    }
    this.wsBridges.clear()
  }

  private handleFrameSafely(frame: V2Frame): void {
    try {
      this.handleFrame(frame)
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err)
      this.gatekeeper.logger.warn?.('harness-gatekeeper: malformed v2 frame rejected', {
        streamId: frame.streamId,
        msgType: frame.msgType,
        error: message,
      })
      if (frame.streamId > 0) {
        this.abortStream(frame.streamId, 'bad_frame')
        this.session.sendStreamReset(frame.streamId, 'BAD_FRAME', message)
      }
    }
  }

  private handleFrame(frame: V2Frame): void {
    if (frame.channel === V2Channel.CONTROL && frame.msgType === V2MsgType.STREAM_RESET) {
      this.abortStream(frame.streamId, 'stream_reset')
      return
    }
    if (frame.channel !== V2Channel.DSH_NATIVE) return

    switch (frame.msgType) {
      case V2MsgType.HTTP_REQ_HEAD:
        this.handleHttpReqHead(frame)
        return
      case V2MsgType.HTTP_REQ_DATA:
        this.handleHttpReqData(frame)
        return
      case V2MsgType.WS_OPEN:
        this.handleWsOpen(frame).catch((err) => {
          this.rejectWsOpen(frame.streamId, 500, err instanceof Error ? err.message : String(err))
        })
        return
      case V2MsgType.WS_TEXT: {
        const ws = this.wsBridges.get(frame.streamId)
        if (!ws) return
        ws.sendText(Buffer.from(frame.payload).toString('utf8'))
        if (frame.payload.byteLength > 0) {
          this.session.reportStreamConsumed(frame.streamId, frame.payload.byteLength)
        }
        return
      }
      case V2MsgType.WS_BINARY: {
        const ws = this.wsBridges.get(frame.streamId)
        if (!ws) return
        ws.sendBinary(frame.payload)
        if (frame.payload.byteLength > 0) {
          this.session.reportStreamConsumed(frame.streamId, frame.payload.byteLength)
        }
        return
      }
      case V2MsgType.WS_PING: {
        this.wsBridges.get(frame.streamId)?.ping(frame.payload)
        return
      }
      case V2MsgType.WS_PONG: {
        this.wsBridges.get(frame.streamId)?.pong(frame.payload)
        return
      }
      case V2MsgType.WS_CLOSE: {
        const pending = this.pendingWsOpens.get(frame.streamId)
        if (pending) {
          pending.cancelled = true
          pending.reason = 'closed_before_open'
        }
        const ws = this.wsBridges.get(frame.streamId)
        if (!ws) return
        this.wsBridges.delete(frame.streamId)
        let info: V2WsClosePayload = { code: 1000, reason: '' }
        if (frame.payload.byteLength > 0) {
          try {
            info = decodeJsonPayload<V2WsClosePayload>(frame.payload)
          } catch {
            // ignore
          }
        }
        ws.close(info.code, info.reason)
        this.session.clearStreamState(frame.streamId)
        return
      }
    }
  }

  private abortStream(streamId: number, reason: string): void {
    const upload = this.httpStreams.get(streamId)
    if (upload) {
      this.httpStreams.delete(streamId)
      upload.error = new Error(reason)
      upload.ended = true
      upload.abort.abort(upload.error)
      while (upload.waiters.length > 0) upload.waiters.shift()!(null)
    }
    const request = this.httpRequests.get(streamId)
    if (request) {
      this.httpRequests.delete(streamId)
      request.finished = true
      request.abort.abort(new Error(reason))
    }
    const pending = this.pendingWsOpens.get(streamId)
    if (pending) {
      pending.cancelled = true
      pending.reason = reason
    }
    const ws = this.wsBridges.get(streamId)
    if (ws) {
      this.wsBridges.delete(streamId)
      ws.close(1001, reason)
    }
  }

  private handleHttpReqHead(frame: V2Frame): void {
    const streamId = frame.streamId
    let head: V2HttpReqHeadPayload
    try {
      head = decodeJsonPayload<V2HttpReqHeadPayload>(frame.payload)
      if (!head || typeof head.method !== 'string' || typeof head.path !== 'string') {
        throw new Error('HTTP_REQ_HEAD requires string method and path')
      }
    } catch (err) {
      this.session.sendStreamReset(streamId, 'BAD_REQUEST', err instanceof Error ? err.message : String(err))
      return
    }
    const fin = (frame.flags & V2Flags.FIN) !== 0

    const abort = new AbortController()
    const request: ActiveHttpRequest = { abort, finished: false }
    this.httpRequests.set(streamId, request)
    let bodyStream: AsyncIterable<Uint8Array> | undefined

    if (!fin) {
      const upload: ActiveHttpUploadStream = {
        chunks: [],
        waiters: [],
        ended: false,
        abort,
      }
      this.httpStreams.set(streamId, upload)
      const session = this.session
      bodyStream = {
        [Symbol.asyncIterator]() {
          return {
            async next(): Promise<IteratorResult<Uint8Array>> {
              if (upload.chunks.length > 0) {
                const chunk = upload.chunks.shift()!
                if (chunk.byteLength > 0) {
                  session.reportStreamConsumed(streamId, chunk.byteLength)
                }
                return { done: false, value: chunk }
              }
              if (upload.error) throw upload.error
              if (upload.ended) return { done: true, value: undefined }
              const next = await new Promise<Uint8Array | null>((resolve) => {
                upload.waiters.push(resolve)
              })
              if (next === null) {
                if (upload.error) throw upload.error
                return { done: true, value: undefined }
              }
              if (next.byteLength > 0) {
                session.reportStreamConsumed(streamId, next.byteLength)
              }
              return { done: false, value: next }
            },
          }
        },
      }
    }

    let headSent = false
    const cleanup = () => {
      this.httpStreams.delete(streamId)
      if (this.httpRequests.get(streamId) === request) {
        this.httpRequests.delete(streamId)
      }
    }

    void this.gatekeeper
      .handleHttp(
        {
          caller: this.caller,
          method: head.method,
          path: head.path,
          headers: head.headers ?? {},
          bodyStream,
          signal: abort.signal,
        },
        {
          onHead: (resHead) => {
            if (request.finished) return
            headSent = true
            this.session.sendMessage({
              channel: V2Channel.DSH_NATIVE,
              msgType: V2MsgType.HTTP_RES_HEAD,
              streamId,
              flags: resHead.hasBody ? V2Flags.NONE : V2Flags.FIN,
              payload: encodeJsonPayload({
                status: resHead.status,
                statusText: resHead.statusText,
                headers: resHead.headers,
              } satisfies V2HttpResHeadPayload),
            })
          },
          onChunk: async (chunk) => {
            if (request.finished || chunk.byteLength === 0) return
            this.session.sendMessage({
              channel: V2Channel.DSH_NATIVE,
              msgType: V2MsgType.HTTP_RES_DATA,
              streamId,
              flags: V2Flags.NONE,
              payload: chunk,
            })
            const writable = await this.session.waitForStreamWritable(streamId)
            if (!writable || request.finished) {
              throw new Error('v2 stream closed while streaming response')
            }
          },
          onEnd: () => {
            if (request.finished) return
            request.finished = true
            cleanup()
            if (headSent) {
              this.session.sendMessage({
                channel: V2Channel.DSH_NATIVE,
                msgType: V2MsgType.HTTP_RES_DATA,
                streamId,
                flags: V2Flags.FIN,
                payload: new Uint8Array(0),
              })
            }
          },
          onError: (err) => {
            if (request.finished) return
            request.finished = true
            cleanup()
            if (!headSent) {
              const errBody = Buffer.from(
                JSON.stringify({ ok: false, error: { code: 'gatekeeper/upstream-error', message: err.message } }),
                'utf8',
              )
              this.session.sendMessage({
                channel: V2Channel.DSH_NATIVE,
                msgType: V2MsgType.HTTP_RES_HEAD,
                streamId,
                flags: V2Flags.NONE,
                payload: encodeJsonPayload({
                  status: 502,
                  statusText: 'Bad Gateway',
                  headers: {
                    'content-type': 'application/json; charset=utf-8',
                    'content-length': String(errBody.byteLength),
                  },
                } satisfies V2HttpResHeadPayload),
              })
              this.session.sendMessage({
                channel: V2Channel.DSH_NATIVE,
                msgType: V2MsgType.HTTP_RES_DATA,
                streamId,
                flags: V2Flags.FIN,
                payload: errBody,
              })
            } else {
              this.session.sendStreamReset(streamId, 'UPSTREAM_ERROR', err.message)
            }
          },
        },
      )
      .catch((err) => {
        if (!request.finished) {
          request.finished = true
          cleanup()
          abort.abort(err instanceof Error ? err : new Error(String(err)))
          this.session.sendStreamReset(
            streamId,
            'INTERNAL_ERROR',
            err instanceof Error ? err.message : String(err),
          )
        }
      })
  }

  private handleHttpReqData(frame: V2Frame): void {
    const upload = this.httpStreams.get(frame.streamId)
    if (!upload) return
    if (frame.payload.byteLength > 0) {
      const waiter = upload.waiters.shift()
      if (waiter) {
        waiter(frame.payload)
      } else {
        upload.chunks.push(frame.payload)
      }
    }
    if ((frame.flags & V2Flags.FIN) !== 0) {
      upload.ended = true
      this.httpStreams.delete(frame.streamId)
      while (upload.waiters.length > 0) {
        upload.waiters.shift()!(null)
      }
    }
  }

  private rejectWsOpen(streamId: number, status: number, message: string): void {
    this.pendingWsOpens.delete(streamId)
    this.session.sendMessage({
      channel: V2Channel.DSH_NATIVE,
      msgType: V2MsgType.WS_OPEN_ACK,
      streamId,
      flags: V2Flags.FIN,
      payload: encodeJsonPayload({
        accepted: false,
        status,
        error: message,
      } satisfies V2WsOpenAckPayload),
    })
  }

  private streamBackpressure(streamId: number): Promise<void> | undefined {
    if (this.session.scheduler.streamQueuedBytes(streamId) < V2_DEFAULT_STREAM_HIGH_WATER_BYTES) {
      return undefined
    }
    return this.session.waitForStreamWritable(streamId).then((writable) => {
      if (!writable && this.wsBridges.has(streamId)) {
        this.abortStream(streamId, 'v2_stream_unwritable')
      }
    })
  }

  private async handleWsOpen(frame: V2Frame): Promise<void> {
    const streamId = frame.streamId
    let open: V2WsOpenPayload
    try {
      open = decodeJsonPayload<V2WsOpenPayload>(frame.payload)
      if (!open || typeof open.path !== 'string') {
        throw new Error('WS_OPEN requires a string path')
      }
    } catch (err) {
      this.rejectWsOpen(streamId, 400, err instanceof Error ? err.message : String(err))
      return
    }
    const pending: PendingWsOpen = { cancelled: false }
    this.pendingWsOpens.set(streamId, pending)

    const bridge = await this.gatekeeper.handleWebSocket(
      {
        caller: this.caller,
        path: open.path,
        protocols: Array.isArray(open.protocols) ? open.protocols : undefined,
      },
      {
        onOpen: (protocol) => {
          if (pending.cancelled) return
          this.session.sendMessage({
            channel: V2Channel.DSH_NATIVE,
            msgType: V2MsgType.WS_OPEN_ACK,
            streamId,
            flags: V2Flags.NONE,
            payload: encodeJsonPayload({
              accepted: true,
              status: 101,
              ...(protocol ? { protocol } : {}),
            } satisfies V2WsOpenAckPayload),
          })
        },
        onText: (text) => {
          this.session.sendMessage({
            channel: V2Channel.DSH_NATIVE,
            msgType: V2MsgType.WS_TEXT,
            streamId,
            flags: V2Flags.NONE,
            payload: Buffer.from(text, 'utf8'),
          })
          return this.streamBackpressure(streamId)
        },
        onBinary: (data) => {
          this.session.sendMessage({
            channel: V2Channel.DSH_NATIVE,
            msgType: V2MsgType.WS_BINARY,
            streamId,
            flags: V2Flags.NONE,
            payload: data,
          })
          return this.streamBackpressure(streamId)
        },
        onPing: (data) => {
          this.session.sendMessage({
            channel: V2Channel.DSH_NATIVE,
            msgType: V2MsgType.WS_PING,
            streamId,
            flags: V2Flags.NONE,
            payload: data,
          })
        },
        onPong: (data) => {
          this.session.sendMessage({
            channel: V2Channel.DSH_NATIVE,
            msgType: V2MsgType.WS_PONG,
            streamId,
            flags: V2Flags.NONE,
            payload: data,
          })
        },
        onClose: (code, reason) => {
          this.wsBridges.delete(streamId)
          if (code === 1009) {
            this.session.clearStreamState(streamId)
          }
          this.session.sendMessage({
            channel: V2Channel.DSH_NATIVE,
            msgType: V2MsgType.WS_CLOSE,
            streamId,
            flags: V2Flags.FIN,
            payload: encodeJsonPayload({ code, reason } satisfies V2WsClosePayload),
          })
        },
        onError: (status, message) => {
          this.wsBridges.delete(streamId)
          this.rejectWsOpen(streamId, status, message)
        },
      },
    )

    if (this.pendingWsOpens.get(streamId) === pending) {
      this.pendingWsOpens.delete(streamId)
    }
    if (bridge) {
      if (this.session.currentState === 'closed' || pending.cancelled) {
        bridge.close(1001, pending.reason ?? 'session closed')
        return
      }
      this.wsBridges.set(streamId, bridge)
    }
  }
}

export interface V2ServerAdapterOptions {
  readonly protocol?: string
  readonly protocolAliases?: readonly string[]
  readonly graceTtlMs?: number
  readonly ringBufferBytes?: number
  readonly onServeExtFrame?: (frame: V2Frame, session: V2MuxSession) => void | Promise<void>
}

/**
 * Entry A: Registers `harness.dsh.v2` (preferred) plus any configured compatibility
 * protocol aliases on `DeviceNetworkService` and feeds accepted v2 sessions into `GatekeeperCore`.
 */
export class V2ServerAdapter {
  readonly protocol: string
  readonly protocols: readonly string[]
  readonly registry: V2SessionRegistry
  private readonly gatekeeper: GatekeeperCore
  private readonly handlers = new Map<string, V2GatekeeperSessionHandler>()

  constructor(gatekeeper: GatekeeperCore, options: V2ServerAdapterOptions = {}) {
    this.gatekeeper = gatekeeper
    this.protocol = options.protocol ?? gatekeeper.config.protocol ?? V2_PROTOCOL_ID
    this.protocols = resolveNegotiatedProtocols(
      this.protocol,
      options.protocolAliases ?? gatekeeper.config.protocolAliases,
    )
    this.registry = new V2SessionRegistry({
      protocol: this.protocol,
      graceTtlMs: options.graceTtlMs ?? gatekeeper.config.graceTtlMs,
      ringBufferBytes: options.ringBufferBytes ?? gatekeeper.config.ringBufferBytes,
      onServeExtFrame: options.onServeExtFrame,
    })
  }

  getHandler(resumeSessionId: string): V2GatekeeperSessionHandler | undefined {
    return this.handlers.get(resumeSessionId)
  }

  get liveStreamCount(): number {
    let total = 0
    for (const h of this.handlers.values()) {
      total += h.activeWsCount + h.activeHttpCount
    }
    return total
  }

  async acceptStream(
    transport: V2ByteStream,
    caller: CallerContext,
    negotiatedProtocol = this.protocol,
  ): Promise<V2AcceptResult> {
    const identity: V2CallerIdentity = {
      peerId: caller.peerId,
      userId: caller.userId,
    }
    return await this.registry.acceptTransport(
      transport,
      identity,
      (session) => {
        const handler = new V2GatekeeperSessionHandler(session, caller, this.gatekeeper)
        this.handlers.set(session.resumeSessionId, handler)
        session.onClose(() => {
          this.handlers.delete(session.resumeSessionId)
        })
      },
      negotiatedProtocol,
    )
  }

  bindDeviceNetwork(network: GatekeeperNetworkLike): DisposeFn {
    const disposeRevoked = network.onInboundRevoked((peerDeviceNetId) => {
      void this.registry.revokePeer(peerDeviceNetId, 'inbound_access_revoked')
    })

    const handlerDisposers: DisposeFn[] = []
    for (const protocolId of this.protocols) {
      const disposeHandler = network.handle(
        protocolId,
        async (channel: DNChannelLike, context: DNChannelContextLike) => {
          const peerId = context.peer.id || channel.deviceId || 'unknown-peer'
          let caller: CallerContext
          try {
            caller = await resolveDeviceNetCaller(
              peerId,
              network,
              this.gatekeeper.config.resolveDeviceNetCaller,
            )
          } catch (err) {
            this.gatekeeper.logger.warn?.('harness-gatekeeper: rejected inbound v2 peer', {
              peerId,
              protocol: protocolId,
              error: err instanceof Error ? err.message : String(err),
            })
            channel.abort(err instanceof Error ? err : new Error(String(err)))
            return
          }

          const stream: V2ByteStream = {
            id: channel.id,
            read: () => channel.read(),
            write: (data) => channel.write(data),
            close: () => channel.close(),
            abort: (err) => channel.abort(err),
          }
          const result = await this.acceptStream(stream, caller, protocolId)
          if (result.accepted && channel.closed) {
            await channel.closed
          }
        },
      )
      handlerDisposers.push(disposeHandler)
    }

    return () => {
      disposeRevoked()
      for (const dispose of handlerDisposers.splice(0)) {
        try {
          dispose()
        } catch {
          // ignore
        }
      }
      void this.registry.closeAll('adapter_disposed')
    }
  }

  async close(): Promise<void> {
    await this.registry.closeAll('server_closed')
  }
}
