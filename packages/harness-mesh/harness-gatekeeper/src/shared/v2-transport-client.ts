import {
  V2Channel,
  V2Flags,
  V2MsgType,
  V2_DEFAULT_GRACE_TTL_MS,
  V2_DEFAULT_RING_BUFFER_BYTES,
  V2_PROTOCOL_ID,
  V2_VERSION,
  decodeJsonPayload,
  encodeFrame,
  encodeJsonPayload,
  type V2Frame,
  type V2HelloAckPayload,
  type V2HelloPayload,
  type V2HttpReqHeadPayload,
  type V2HttpResHeadPayload,
  type V2ResyncRequiredPayload,
  type V2StreamResetPayload,
  type V2WsClosePayload,
  type V2WsOpenAckPayload,
  type V2WsOpenPayload,
} from './v2-protocol'
import {
  V2MuxSession,
  readFirstHandshakeFrame,
  type V2ByteStream,
  type V2MuxSessionOptions,
} from './v2-session'

export class V2ResyncRequiredError extends Error {
  readonly code = 'RESYNC_REQUIRED'
  readonly reason: V2ResyncRequiredPayload['reason']

  constructor(payload: V2ResyncRequiredPayload) {
    super(`Resync required (${payload.reason}): ${payload.message}`)
    this.name = 'V2ResyncRequiredError'
    this.reason = payload.reason
  }
}

export interface V2HttpResponse {
  readonly status: number
  readonly statusText: string
  readonly headers: Record<string, string | string[]>
  readonly body: Buffer
  text(): string
  json<T = unknown>(): T
}

export interface V2StreamingHttpResponse {
  readonly status: number
  readonly statusText: string
  readonly headers: Record<string, string | string[]>
  readonly chunks: AsyncIterable<Uint8Array>
  readAll(): Promise<Buffer>
}

export interface V2VirtualWebSocketMessage {
  readonly type: 'text' | 'binary'
  readonly data: string | Buffer
}

export class V2VirtualWebSocket {
  readonly streamId: number
  readonly protocol?: string

  private readonly session: V2MuxSession
  private readonly messageQueue: V2VirtualWebSocketMessage[] = []
  private readonly messageWaiters: Array<(msg: V2VirtualWebSocketMessage | null) => void> = []
  private readonly messageListeners = new Set<(msg: V2VirtualWebSocketMessage) => void>()
  private readonly closeListeners = new Set<(info: V2WsClosePayload) => void>()
  private closed = false
  private closeInfo: V2WsClosePayload | null = null

  constructor(session: V2MuxSession, streamId: number, protocol?: string) {
    this.session = session
    this.streamId = streamId
    this.protocol = protocol
  }

  get isClosed(): boolean {
    return this.closed
  }

  async waitWritable(highWaterBytes?: number): Promise<boolean> {
    if (this.closed) return false
    const ok = await this.session.waitForStreamWritable(this.streamId, highWaterBytes)
    return ok && !this.closed
  }

  sendText(text: string): void {
    if (this.closed) throw new Error('V2VirtualWebSocket is closed')
    this.session.sendMessage({
      channel: V2Channel.DSH_NATIVE,
      msgType: V2MsgType.WS_TEXT,
      streamId: this.streamId,
      payload: Buffer.from(text, 'utf8'),
    })
  }

  sendBinary(data: Uint8Array): void {
    if (this.closed) throw new Error('V2VirtualWebSocket is closed')
    this.session.sendMessage({
      channel: V2Channel.DSH_NATIVE,
      msgType: V2MsgType.WS_BINARY,
      streamId: this.streamId,
      payload: data,
    })
  }

  close(code = 1000, reason = ''): void {
    if (this.closed) return
    this.session.sendMessage({
      channel: V2Channel.DSH_NATIVE,
      msgType: V2MsgType.WS_CLOSE,
      streamId: this.streamId,
      flags: V2Flags.FIN,
      payload: encodeJsonPayload({ code, reason } satisfies V2WsClosePayload),
    })
    this.markClosed({ code, reason })
  }

  onMessage(listener: (msg: V2VirtualWebSocketMessage) => void): () => void {
    this.messageListeners.add(listener)
    return () => this.messageListeners.delete(listener)
  }

  onClose(listener: (info: V2WsClosePayload) => void): () => void {
    if (this.closeInfo) {
      listener(this.closeInfo)
      return () => {}
    }
    this.closeListeners.add(listener)
    return () => this.closeListeners.delete(listener)
  }

  async nextMessage(timeoutMs?: number): Promise<V2VirtualWebSocketMessage | null> {
    if (this.messageQueue.length > 0) {
      const msg = this.messageQueue.shift()!
      const bytes = typeof msg.data === 'string' ? Buffer.byteLength(msg.data, 'utf8') : msg.data.byteLength
      if (bytes > 0) this.session.reportStreamConsumed(this.streamId, bytes)
      return msg
    }
    if (this.closed) return null
    return new Promise<V2VirtualWebSocketMessage | null>((resolve, reject) => {
      let timer: ReturnType<typeof setTimeout> | undefined
      const waiter = (msg: V2VirtualWebSocketMessage | null) => {
        if (timer) clearTimeout(timer)
        if (msg) {
          const bytes = typeof msg.data === 'string' ? Buffer.byteLength(msg.data, 'utf8') : msg.data.byteLength
          if (bytes > 0) this.session.reportStreamConsumed(this.streamId, bytes)
        }
        resolve(msg)
      }
      if (timeoutMs && timeoutMs > 0) {
        timer = setTimeout(() => {
          const idx = this.messageWaiters.indexOf(waiter)
          if (idx >= 0) this.messageWaiters.splice(idx, 1)
          reject(new Error(`V2VirtualWebSocket: nextMessage timed out after ${timeoutMs}ms`))
        }, timeoutMs)
      }
      this.messageWaiters.push(waiter)
    })
  }

  pushIncoming(msg: V2VirtualWebSocketMessage): void {
    if (this.closed) return
    if (this.messageListeners.size > 0) {
      for (const listener of [...this.messageListeners]) {
        listener(msg)
      }
      const bytes = typeof msg.data === 'string' ? Buffer.byteLength(msg.data, 'utf8') : msg.data.byteLength
      if (bytes > 0) this.session.reportStreamConsumed(this.streamId, bytes)
      return
    }
    const waiter = this.messageWaiters.shift()
    if (waiter) {
      waiter(msg)
    } else {
      this.messageQueue.push(msg)
    }
  }

  markClosed(info: V2WsClosePayload): void {
    if (this.closed) return
    this.closed = true
    this.closeInfo = info
    this.session.clearStreamState(this.streamId)
    while (this.messageWaiters.length > 0) {
      this.messageWaiters.shift()!(null)
    }
    for (const listener of [...this.closeListeners]) {
      listener(info)
    }
  }
}

interface PendingHttpStream {
  headResolved: boolean
  resolveHead: (res: V2StreamingHttpResponse) => void
  rejectHead: (err: Error) => void
  chunks: Uint8Array[]
  chunkWaiters: Array<(chunk: Uint8Array | null) => void>
  ended: boolean
  error?: Error
  detachAbort?: () => void
}

function abortReason(signal: AbortSignal): Error {
  const reason = signal.reason
  if (reason instanceof Error) return reason
  return Object.assign(new Error(typeof reason === 'string' ? reason : 'request aborted'), { name: 'AbortError' })
}

interface PendingWsOpen {
  resolve: (ws: V2VirtualWebSocket) => void
  reject: (err: Error) => void
}

export interface V2TransportClientOptions {
  readonly protocol?: string
  readonly ringBufferBytes?: number
  readonly graceTtlMs?: number
  readonly handshakeTimeoutMs?: number
  readonly schedulerOptions?: V2MuxSessionOptions['schedulerOptions']
  readonly onFrameSent?: (frame: V2Frame) => void
}

export class V2TransportClient {
  readonly session: V2MuxSession
  private readonly protocol: string
  private readonly handshakeTimeoutMs: number
  private readonly httpStreams = new Map<number, PendingHttpStream>()
  private readonly pendingWsOpens = new Map<number, PendingWsOpen>()
  private readonly activeWs = new Map<number, V2VirtualWebSocket>()
  private readonly streamResetListeners = new Map<number, (payload: V2StreamResetPayload) => void>()

  constructor(options: V2TransportClientOptions = {}) {
    this.protocol = options.protocol ?? V2_PROTOCOL_ID
    this.handshakeTimeoutMs = options.handshakeTimeoutMs ?? 10_000
    this.session = new V2MuxSession({
      role: 'client',
      ringBufferBytes: options.ringBufferBytes ?? V2_DEFAULT_RING_BUFFER_BYTES,
      graceTtlMs: options.graceTtlMs ?? V2_DEFAULT_GRACE_TTL_MS,
      schedulerOptions: options.schedulerOptions,
      onFrameSent: options.onFrameSent,
    })

    this.session.onFrame((frame) => this.handleFrame(frame))
    this.session.onClose((reason) => {
      const err = new Error(`V2TransportClient closed: ${reason}`)
      for (const [, pending] of this.httpStreams) {
        if (!pending.headResolved) pending.rejectHead(err)
        pending.error = err
        pending.ended = true
        while (pending.chunkWaiters.length > 0) pending.chunkWaiters.shift()!(null)
      }
      this.httpStreams.clear()
      for (const [, open] of this.pendingWsOpens) {
        open.reject(err)
      }
      this.pendingWsOpens.clear()
      for (const [, ws] of this.activeWs) {
        ws.markClosed({ code: 1006, reason })
      }
      this.activeWs.clear()
    })
  }

  get resumeSessionId(): string {
    return this.session.resumeSessionId
  }

  get reconnectionToken(): string {
    return this.session.reconnectionToken
  }

  get lastReceivedSeq(): number {
    return this.session.peerLastReceivedSeq
  }

  async connect(transport: V2ByteStream, protocol = this.protocol): Promise<V2HelloAckPayload> {
    const hello: V2HelloPayload = { version: V2_VERSION, protocol }
    const helloFrame: V2Frame = {
      version: V2_VERSION,
      channel: V2Channel.CONTROL,
      flags: V2Flags.SYN,
      msgType: V2MsgType.HELLO,
      streamId: 0,
      seq: 0,
      payload: encodeJsonPayload(hello),
    }
    await transport.write(encodeFrame(helloFrame))

    const { frame, extraFrames, parser } = await readFirstHandshakeFrame(transport, this.handshakeTimeoutMs)
    if (frame.channel === V2Channel.CONTROL && frame.msgType === V2MsgType.RESYNC_REQUIRED) {
      const payload = decodeJsonPayload<V2ResyncRequiredPayload>(frame.payload)
      await transport.close().catch(() => {})
      throw new V2ResyncRequiredError(payload)
    }
    if (frame.channel !== V2Channel.CONTROL || frame.msgType !== V2MsgType.HELLO_ACK) {
      await transport.close().catch(() => {})
      throw new Error(`V2TransportClient: expected HELLO_ACK, got msgType=${frame.msgType}`)
    }

    const ack = decodeJsonPayload<V2HelloAckPayload>(frame.payload)
    this.session.resumeSessionId = ack.resumeSessionId
    this.session.reconnectionToken = ack.reconnectionToken
    this.session.attachTransport(transport, { preBufferedFrames: extraFrames, parser })
    return ack
  }

  async reconnect(
    transport: V2ByteStream,
    overrides?: {
      protocol?: string
      resumeSessionId?: string
      reconnectionToken?: string
      lastReceivedSeq?: number
    },
  ): Promise<V2HelloAckPayload> {
    const hello: V2HelloPayload = {
      version: V2_VERSION,
      protocol: overrides?.protocol ?? this.protocol,
      resumeSessionId: overrides?.resumeSessionId ?? this.session.resumeSessionId,
      reconnectionToken: overrides?.reconnectionToken ?? this.session.reconnectionToken,
      lastReceivedSeq: overrides?.lastReceivedSeq ?? this.session.peerLastReceivedSeq,
      streamCredits: this.session.getReceiveCreditTotals(),
    }
    const helloFrame: V2Frame = {
      version: V2_VERSION,
      channel: V2Channel.CONTROL,
      flags: V2Flags.SYN,
      msgType: V2MsgType.HELLO,
      streamId: 0,
      seq: 0,
      payload: encodeJsonPayload(hello),
    }
    await transport.write(encodeFrame(helloFrame))

    const { frame, extraFrames, parser } = await readFirstHandshakeFrame(transport, this.handshakeTimeoutMs)
    if (frame.channel === V2Channel.CONTROL && frame.msgType === V2MsgType.RESYNC_REQUIRED) {
      const payload = decodeJsonPayload<V2ResyncRequiredPayload>(frame.payload)
      await transport.close().catch(() => {})
      throw new V2ResyncRequiredError(payload)
    }
    if (frame.channel !== V2Channel.CONTROL || frame.msgType !== V2MsgType.HELLO_ACK) {
      await transport.close().catch(() => {})
      throw new Error(`V2TransportClient: expected HELLO_ACK on reconnect, got msgType=${frame.msgType}`)
    }

    const ack = decodeJsonPayload<V2HelloAckPayload>(frame.payload)
    this.session.applyPeerCreditTotals(ack.streamCredits)
    const clientReplay = this.session.prepareReplayFor(ack.serverLastReceivedSeq)
    const replayFrames = clientReplay.ok ? clientReplay.frames : []
    this.session.attachTransport(transport, {
      preBufferedFrames: extraFrames,
      replayFrames,
      parser,
    })
    return ack
  }

  requestStream(params: {
    method: string
    path: string
    headers?: Record<string, string | string[]>
    body?: Uint8Array | string | AsyncIterable<Uint8Array>
    signal?: AbortSignal
  }): Promise<V2StreamingHttpResponse> {
    const streamId = this.session.allocateStreamId()
    return new Promise<V2StreamingHttpResponse>((resolveHead, rejectHead) => {
      const state: PendingHttpStream = {
        headResolved: false,
        resolveHead,
        rejectHead,
        chunks: [],
        chunkWaiters: [],
        ended: false,
      }
      if (params.signal?.aborted) {
        this.session.clearStreamState(streamId)
        rejectHead(abortReason(params.signal))
        return
      }
      this.httpStreams.set(streamId, state)
      if (params.signal) {
        const signal = params.signal
        const onAbort = () => this.cancelHttpStream(streamId, abortReason(signal))
        signal.addEventListener('abort', onAbort, { once: true })
        state.detachAbort = () => signal.removeEventListener('abort', onAbort)
      }

      const headPayload: V2HttpReqHeadPayload = {
        method: params.method.toUpperCase(),
        path: params.path,
        headers: params.headers ?? {},
      }

      const hasBody = params.body !== undefined
      this.session.sendMessage({
        channel: V2Channel.DSH_NATIVE,
        msgType: V2MsgType.HTTP_REQ_HEAD,
        streamId,
        flags: hasBody ? V2Flags.SYN : V2Flags.SYN | V2Flags.FIN,
        payload: encodeJsonPayload(headPayload),
      })

      if (hasBody) {
        const body = params.body!
        if (typeof body === 'string' || body instanceof Uint8Array) {
          const bytes = typeof body === 'string' ? Buffer.from(body, 'utf8') : body
          this.session.sendMessage({
            channel: V2Channel.DSH_NATIVE,
            msgType: V2MsgType.HTTP_REQ_DATA,
            streamId,
            flags: V2Flags.FIN,
            payload: bytes,
          })
        } else {
          void (async () => {
            try {
              for await (const chunk of body) {
                if (state.ended || state.error) return
                if (chunk.byteLength > 0) {
                  this.session.sendMessage({
                    channel: V2Channel.DSH_NATIVE,
                    msgType: V2MsgType.HTTP_REQ_DATA,
                    streamId,
                    flags: V2Flags.NONE,
                    payload: chunk,
                  })
                  const writable = await this.session.waitForStreamWritable(streamId)
                  if (!writable || state.error) return
                }
              }
              if (state.error) return
              this.session.sendMessage({
                channel: V2Channel.DSH_NATIVE,
                msgType: V2MsgType.HTTP_REQ_DATA,
                streamId,
                flags: V2Flags.FIN,
                payload: new Uint8Array(0),
              })
            } catch (err) {
              this.session.sendStreamReset(
                streamId,
                'REQUEST_BODY_ERROR',
                err instanceof Error ? err.message : String(err),
              )
            }
          })()
        }
      }
    })
  }

  private cancelHttpStream(streamId: number, reason: Error): void {
    const http = this.httpStreams.get(streamId)
    if (!http) return
    this.httpStreams.delete(streamId)
    http.detachAbort?.()
    http.error = reason
    http.ended = true
    if (!http.headResolved) http.rejectHead(reason)
    while (http.chunkWaiters.length > 0) http.chunkWaiters.shift()!(null)
    if (this.session.currentState !== 'closed') {
      this.session.sendStreamReset(streamId, 'CANCELLED', reason.message || 'request cancelled')
    }
  }

  async request(params: {
    method: string
    path: string
    headers?: Record<string, string | string[]>
    body?: Uint8Array | string | AsyncIterable<Uint8Array>
  }): Promise<V2HttpResponse> {
    const streamRes = await this.requestStream(params)
    const body = await streamRes.readAll()
    return {
      status: streamRes.status,
      statusText: streamRes.statusText,
      headers: streamRes.headers,
      body,
      text: () => body.toString('utf8'),
      json: <T = unknown>() => JSON.parse(body.toString('utf8')) as T,
    }
  }

  openWebSocket(params: {
    path: string
    headers?: Record<string, string | string[]>
    protocols?: string[]
  }): Promise<V2VirtualWebSocket> {
    const streamId = this.session.allocateStreamId()
    return new Promise<V2VirtualWebSocket>((resolve, reject) => {
      this.pendingWsOpens.set(streamId, { resolve, reject })
      const payload: V2WsOpenPayload = {
        path: params.path,
        headers: params.headers,
        protocols: params.protocols,
      }
      this.session.sendMessage({
        channel: V2Channel.DSH_NATIVE,
        msgType: V2MsgType.WS_OPEN,
        streamId,
        flags: V2Flags.SYN,
        payload: encodeJsonPayload(payload),
      })
    })
  }

  probeServeExtChannel(payload = new Uint8Array([1, 2, 3])): Promise<V2StreamResetPayload> {
    const streamId = this.session.allocateStreamId()
    return new Promise<V2StreamResetPayload>((resolve) => {
      this.streamResetListeners.set(streamId, resolve)
      this.session.sendMessage({
        channel: V2Channel.SERVE_EXT,
        msgType: V2MsgType.EXT_OPEN,
        streamId,
        flags: V2Flags.SYN,
        payload,
      })
    })
  }

  async close(reason = 'client_close'): Promise<void> {
    await this.session.goAway(reason)
  }

  private handleFrame(frame: V2Frame): void {
    if (frame.channel === V2Channel.CONTROL && frame.msgType === V2MsgType.STREAM_RESET) {
      const reset = decodeJsonPayload<V2StreamResetPayload>(frame.payload)
      const resetListener = this.streamResetListeners.get(frame.streamId)
      if (resetListener) {
        this.streamResetListeners.delete(frame.streamId)
        resetListener(reset)
      }
      const err = Object.assign(new Error(`Stream reset (${reset.code}): ${reset.message}`), {
        code: reset.code,
      })
      const http = this.httpStreams.get(frame.streamId)
      if (http) {
        this.httpStreams.delete(frame.streamId)
        http.detachAbort?.()
        if (!http.headResolved) http.rejectHead(err)
        http.error = err
        http.ended = true
        while (http.chunkWaiters.length > 0) http.chunkWaiters.shift()!(null)
      }
      const wsOpen = this.pendingWsOpens.get(frame.streamId)
      if (wsOpen) {
        this.pendingWsOpens.delete(frame.streamId)
        wsOpen.reject(err)
      }
      const ws = this.activeWs.get(frame.streamId)
      if (ws) {
        this.activeWs.delete(frame.streamId)
        ws.markClosed({ code: 1011, reason: reset.message })
      }
      return
    }

    if (frame.channel !== V2Channel.DSH_NATIVE) return

    switch (frame.msgType) {
      case V2MsgType.HTTP_RES_HEAD: {
        const http = this.httpStreams.get(frame.streamId)
        if (!http) return
        const head = decodeJsonPayload<V2HttpResHeadPayload>(frame.payload)
        const fin = (frame.flags & V2Flags.FIN) !== 0
        if (fin) {
          http.ended = true
          http.detachAbort?.()
          this.httpStreams.delete(frame.streamId)
          this.session.clearStreamState(frame.streamId)
        }
        const session = this.session
        const streamId = frame.streamId
        const cancel = (reason: Error) => this.cancelHttpStream(streamId, reason)
        const chunks: AsyncIterable<Uint8Array> = {
          [Symbol.asyncIterator]() {
            return {
              async next(): Promise<IteratorResult<Uint8Array>> {
                if (http.chunks.length > 0) {
                  const chunk = http.chunks.shift()!
                  if (chunk.byteLength > 0) {
                    session.reportStreamConsumed(streamId, chunk.byteLength)
                  }
                  return { done: false, value: chunk }
                }
                if (http.error) throw http.error
                if (http.ended) return { done: true, value: undefined }
                const nextChunk = await new Promise<Uint8Array | null>((resolve) => {
                  http.chunkWaiters.push(resolve)
                })
                if (nextChunk === null) {
                  if (http.error) throw http.error
                  return { done: true, value: undefined }
                }
                if (nextChunk.byteLength > 0) {
                  session.reportStreamConsumed(streamId, nextChunk.byteLength)
                }
                return { done: false, value: nextChunk }
              },
              async return(): Promise<IteratorResult<Uint8Array>> {
                if (!http.ended) cancel(new Error('response consumer cancelled'))
                return { done: true, value: undefined }
              },
            }
          },
        }
        const response: V2StreamingHttpResponse = {
          status: head.status,
          statusText: head.statusText ?? '',
          headers: head.headers ?? {},
          chunks,
          async readAll() {
            const parts: Uint8Array[] = []
            for await (const part of chunks) {
              parts.push(part)
            }
            return Buffer.concat(parts)
          },
        }
        http.headResolved = true
        http.resolveHead(response)
        return
      }

      case V2MsgType.HTTP_RES_DATA: {
        const http = this.httpStreams.get(frame.streamId)
        if (!http) return
        if (frame.payload.byteLength > 0) {
          const waiter = http.chunkWaiters.shift()
          if (waiter) {
            waiter(frame.payload)
          } else {
            http.chunks.push(frame.payload)
          }
        }
        if ((frame.flags & V2Flags.FIN) !== 0) {
          http.ended = true
          http.detachAbort?.()
          this.httpStreams.delete(frame.streamId)
          this.session.clearStreamState(frame.streamId)
          while (http.chunkWaiters.length > 0) {
            http.chunkWaiters.shift()!(null)
          }
        }
        return
      }

      case V2MsgType.WS_OPEN_ACK: {
        const pending = this.pendingWsOpens.get(frame.streamId)
        if (!pending) return
        this.pendingWsOpens.delete(frame.streamId)
        const ack = decodeJsonPayload<V2WsOpenAckPayload>(frame.payload)
        if (!ack.accepted) {
          this.session.clearStreamState(frame.streamId)
          pending.reject(
            Object.assign(new Error(ack.error ?? `WebSocket rejected (status ${ack.status ?? 403})`), {
              status: ack.status ?? 403,
            }),
          )
          return
        }
        const ws = new V2VirtualWebSocket(this.session, frame.streamId, ack.protocol)
        this.activeWs.set(frame.streamId, ws)
        pending.resolve(ws)
        return
      }

      case V2MsgType.WS_TEXT: {
        const ws = this.activeWs.get(frame.streamId)
        if (!ws) return
        ws.pushIncoming({ type: 'text', data: Buffer.from(frame.payload).toString('utf8') })
        return
      }

      case V2MsgType.WS_BINARY: {
        const ws = this.activeWs.get(frame.streamId)
        if (!ws) return
        ws.pushIncoming({ type: 'binary', data: Buffer.from(frame.payload) })
        return
      }

      case V2MsgType.WS_CLOSE: {
        const ws = this.activeWs.get(frame.streamId)
        if (!ws) return
        this.activeWs.delete(frame.streamId)
        const info = frame.payload.byteLength > 0
          ? decodeJsonPayload<V2WsClosePayload>(frame.payload)
          : { code: 1000, reason: '' }
        ws.markClosed(info)
        return
      }
    }
  }
}
