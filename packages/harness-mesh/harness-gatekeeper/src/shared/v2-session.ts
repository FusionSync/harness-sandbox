import { randomBytes, randomUUID, timingSafeEqual } from 'node:crypto'
import type { Duplex } from 'node:stream'
import {
  V2Channel,
  V2Flags,
  V2FrameParser,
  V2MessageReassembler,
  V2MsgType,
  V2ProtocolError,
  V2_DEFAULT_GRACE_TTL_MS,
  V2_DEFAULT_RING_BUFFER_BYTES,
  V2_DEFAULT_STREAM_HIGH_WATER_BYTES,
  V2_INITIAL_STREAM_CREDIT_BYTES,
  V2_MAX_FRAME_PAYLOAD_BYTES,
  V2_PROTOCOL_ID,
  V2_VERSION,
  chunkPayloadToFrames,
  decodeJsonPayload,
  encodeFrame,
  encodeJsonPayload,
  isFlowControlledFrame,
  isReplayableFrame,
  type V2ChannelId,
  type V2CreditGrantPayload,
  type V2Frame,
  type V2GoAwayPayload,
  type V2HelloAckPayload,
  type V2HelloPayload,
  type V2MsgTypeId,
  type V2PingPongPayload,
  type V2ReplayResPayload,
  type V2ResyncRequiredPayload,
  type V2StreamResetPayload,
} from './v2-protocol'
import { V2ReplayRingBuffer, type V2ReplayRangeResult } from './v2-ring-buffer'
import { V2PriorityScheduler, type V2SchedulerOptions } from './v2-scheduler'

export interface V2ByteStream {
  readonly id?: string
  read(): Promise<Uint8Array | null>
  write(data: Uint8Array): Promise<void>
  close(): Promise<void>
  abort?(error?: Error): void
}

export interface V2CallerIdentity {
  readonly peerId: string
  readonly userId: string
}

export interface V2MuxSessionOptions {
  readonly role: 'client' | 'server'
  readonly resumeSessionId?: string
  readonly reconnectionToken?: string
  readonly callerIdentity?: V2CallerIdentity
  readonly ringBufferBytes?: number
  readonly graceTtlMs?: number
  readonly schedulerOptions?: V2SchedulerOptions
  readonly handshakeTimeoutMs?: number
  readonly onFrameSent?: (frame: V2Frame) => void
  readonly onServeExtFrame?: (frame: V2Frame, session: V2MuxSession) => void | Promise<void>
}

export type V2SessionState = 'idle' | 'active' | 'grace' | 'closed'

export type V2FrameListener = (frame: V2Frame) => void | Promise<void>

export function constantTimeTokenEqual(a: string, b: string): boolean {
  const bufA = Buffer.from(a, 'utf8')
  const bufB = Buffer.from(b, 'utf8')
  if (bufA.byteLength === 0 || bufA.byteLength !== bufB.byteLength) {
    return false
  }
  return timingSafeEqual(bufA, bufB)
}

export function createMemoryByteStreamPair(options?: {
  onWriteAtoB?: (chunk: Uint8Array) => void
  onWriteBtoA?: (chunk: Uint8Array) => void
  chunkWriteDelayMs?: number
}): {
  client: V2ByteStream
  server: V2ByteStream
  cut: (reason?: string) => void
} {
  interface PipeHalf {
    queue: Uint8Array[]
    waiters: Array<(chunk: Uint8Array | null) => void>
    closed: boolean
    abortedError?: Error
  }

  const aToB: PipeHalf = { queue: [], waiters: [], closed: false }
  const bToA: PipeHalf = { queue: [], waiters: [], closed: false }

  const push = (half: PipeHalf, data: Uint8Array) => {
    if (half.closed) throw half.abortedError ?? new Error('stream closed')
    const copy = Uint8Array.from(data)
    const waiter = half.waiters.shift()
    if (waiter) {
      waiter(copy)
      return
    }
    half.queue.push(copy)
  }

  const read = (half: PipeHalf): Promise<Uint8Array | null> => {
    if (half.queue.length > 0) {
      return Promise.resolve(half.queue.shift()!)
    }
    if (half.closed) {
      return Promise.resolve(null)
    }
    return new Promise((resolve) => {
      half.waiters.push(resolve)
    })
  }

  const closeHalf = (half: PipeHalf, error?: Error) => {
    if (half.closed) return
    half.closed = true
    if (error) half.abortedError = error
    while (half.waiters.length > 0) {
      half.waiters.shift()!(null)
    }
  }

  const delay = options?.chunkWriteDelayMs ?? 0

  const makeEnd = (id: string, inbox: PipeHalf, outbox: PipeHalf, onWrite?: (chunk: Uint8Array) => void): V2ByteStream => ({
    id,
    read: () => read(inbox),
    async write(data: Uint8Array) {
      if (outbox.closed) throw outbox.abortedError ?? new Error('stream closed')
      if (delay > 0) {
        await new Promise((r) => setTimeout(r, delay))
      }
      if (outbox.closed) throw outbox.abortedError ?? new Error('stream closed')
      onWrite?.(data)
      push(outbox, data)
    },
    async close() {
      closeHalf(outbox)
      closeHalf(inbox)
    },
    abort(err?: Error) {
      const error = err ?? new Error('stream aborted')
      closeHalf(outbox, error)
      closeHalf(inbox, error)
    },
  })

  const client = makeEnd('mem-client', bToA, aToB, options?.onWriteAtoB)
  const server = makeEnd('mem-server', aToB, bToA, options?.onWriteBtoA)

  return {
    client,
    server,
    cut(reason = 'network link cut') {
      const err = new Error(reason)
      closeHalf(aToB, err)
      closeHalf(bToA, err)
    },
  }
}

export function wrapDuplexAsV2ByteStream(duplex: Duplex, id = 'duplex'): V2ByteStream {
  const queue: Uint8Array[] = []
  const waiters: Array<(chunk: Uint8Array | null) => void> = []
  let ended = false

  const flushNulls = () => {
    ended = true
    while (waiters.length > 0) {
      waiters.shift()!(null)
    }
  }

  duplex.on('data', (chunk: Buffer | Uint8Array) => {
    const bytes = chunk instanceof Uint8Array ? chunk : Buffer.from(chunk)
    const waiter = waiters.shift()
    if (waiter) {
      waiter(bytes)
    } else {
      queue.push(bytes)
    }
  })
  duplex.once('end', flushNulls)
  duplex.once('close', flushNulls)
  duplex.once('error', flushNulls)

  return {
    id,
    read() {
      if (queue.length > 0) return Promise.resolve(queue.shift()!)
      if (ended) return Promise.resolve(null)
      return new Promise((resolve) => {
        waiters.push(resolve)
      })
    },
    write(data: Uint8Array) {
      return new Promise<void>((resolve, reject) => {
        if (duplex.destroyed || duplex.writableEnded) {
          reject(new Error('duplex stream closed'))
          return
        }
        duplex.write(data, (err) => {
          if (err) reject(err)
          else resolve()
        })
      })
    },
    async close() {
      flushNulls()
      duplex.end()
      duplex.destroy()
    },
    abort(error?: Error) {
      flushNulls()
      duplex.destroy(error)
    },
  }
}

export class V2MuxSession {
  readonly role: 'client' | 'server'
  resumeSessionId: string
  reconnectionToken: string
  readonly callerIdentity: V2CallerIdentity
  readonly graceTtlMs: number
  readonly replayBuffer: V2ReplayRingBuffer
  readonly scheduler: V2PriorityScheduler

  private state: V2SessionState = 'idle'
  private transport: V2ByteStream | null = null
  private transportGen = 0
  private parser = new V2FrameParser()
  private reassembler = new V2MessageReassembler()
  private nextSeq = 0
  private lastReceivedSeq = 0
  private nextStreamId: number
  private graceTimer: ReturnType<typeof setTimeout> | null = null
  private flushing = false
  private flushScheduled = false
  private receivedGoAway = false

  private readonly onFrameSent?: (frame: V2Frame) => void
  private readonly onServeExtFrame?: (frame: V2Frame, session: V2MuxSession) => void | Promise<void>
  private readonly frameListeners = new Set<V2FrameListener>()
  private readonly closeListeners = new Set<(reason: string) => void>()
  private readonly graceListeners = new Set<(reason: string) => void>()
  private readonly pongWaiters = new Map<number, (payload: V2PingPongPayload) => void>()

  private readonly pendingReceiveCredit = new Map<number, number>()
  private readonly creditGrantThresholdBytes: number
  private readonly receiveGrantedTotals = new Map<number, number>()
  private readonly preCreditedBytes = new Map<number, number>()
  private handshakeQueue: V2Frame[] = []
  private replayQueue: V2Frame[] = []
  private readonly writableWaiters = new Set<{
    readonly streamId: number
    readonly highWaterBytes: number
    readonly resolve: (writable: boolean) => void
  }>()

  constructor(options: V2MuxSessionOptions) {
    this.role = options.role
    this.resumeSessionId = options.resumeSessionId ?? randomUUID()
    this.reconnectionToken = options.reconnectionToken ?? randomBytes(32).toString('hex')
    this.callerIdentity = options.callerIdentity ?? { peerId: 'local', userId: 'local' }
    this.graceTtlMs = options.graceTtlMs ?? V2_DEFAULT_GRACE_TTL_MS
    this.replayBuffer = new V2ReplayRingBuffer(options.ringBufferBytes ?? V2_DEFAULT_RING_BUFFER_BYTES)
    this.scheduler = new V2PriorityScheduler(options.schedulerOptions)
    this.creditGrantThresholdBytes = Math.max(
      16 * 1024,
      Math.floor(this.scheduler.initialStreamCreditBytes / 4),
    )
    this.nextStreamId = options.role === 'client' ? 1 : 2
    this.onFrameSent = options.onFrameSent
    this.onServeExtFrame = options.onServeExtFrame
  }

  get currentState(): V2SessionState {
    return this.state
  }

  get peerLastReceivedSeq(): number {
    return this.lastReceivedSeq
  }

  get localLastSentSeq(): number {
    return this.nextSeq
  }

  get isConnected(): boolean {
    return this.state === 'active' && this.transport !== null
  }

  allocateStreamId(): number {
    const id = this.nextStreamId
    this.nextStreamId += 2
    this.scheduler.initStream(id)
    return id
  }

  onFrame(listener: V2FrameListener): () => void {
    this.frameListeners.add(listener)
    return () => {
      this.frameListeners.delete(listener)
    }
  }

  onClose(listener: (reason: string) => void): () => void {
    this.closeListeners.add(listener)
    return () => {
      this.closeListeners.delete(listener)
    }
  }

  onGrace(listener: (reason: string) => void): () => void {
    this.graceListeners.add(listener)
    return () => {
      this.graceListeners.delete(listener)
    }
  }

  attachTransport(
    transport: V2ByteStream,
    options?: {
      preBufferedFrames?: readonly V2Frame[]
      replayFrames?: readonly V2Frame[]
      initialControlFrames?: readonly V2Frame[]
      parser?: V2FrameParser
    },
  ): void {
    if (this.state === 'closed') {
      void transport.close().catch(() => {})
      return
    }
    this.clearGraceTimer()
    this.transport = transport
    this.transportGen += 1
    const gen = this.transportGen
    this.state = 'active'
    this.parser = options?.parser ?? new V2FrameParser()

    this.handshakeQueue = options?.initialControlFrames ? [...options.initialControlFrames] : []
    this.replayQueue = options?.replayFrames
      ? [...options.replayFrames]
          .sort((a, b) => a.seq - b.seq)
          .map((frame) => ({ ...frame, flags: frame.flags | V2Flags.REPLAYED }))
      : []

    this.scheduleFlush()
    this.notifyWritable()

    void this.readLoop(transport, gen, options?.preBufferedFrames)
  }

  prepareReplayFor(peerLastReceivedSeq: number): V2ReplayRangeResult {
    return this.replayBuffer.getReplayRange(peerLastReceivedSeq)
  }

  sendMessage(params: {
    channel: V2ChannelId
    msgType: V2MsgTypeId
    streamId?: number
    payload?: Uint8Array
    flags?: number
    maxChunkBytes?: number
  }): readonly V2Frame[] {
    if (this.state === 'closed') {
      return []
    }
    const streamId = params.streamId ?? 0
    const payload = params.payload ?? new Uint8Array(0)
    const replayable = isReplayableFrame(params.channel, params.msgType)
    const assignNow = replayable && this.state === 'grace'

    const frames = chunkPayloadToFrames({
      channel: params.channel,
      msgType: params.msgType,
      streamId,
      payload,
      flags: params.flags ?? V2Flags.NONE,
      maxChunkBytes: params.maxChunkBytes ?? V2_MAX_FRAME_PAYLOAD_BYTES,
      nextSeq: assignNow ? () => ++this.nextSeq : () => 0,
    })

    for (const frame of frames) {
      if (assignNow) {
        this.replayBuffer.push(frame)
      } else if (this.state === 'active' && this.transport) {
        this.scheduler.enqueue(frame)
      }
    }

    if (this.state === 'active' && this.transport) {
      this.scheduleFlush()
    }
    return frames
  }

  sendControlJson(msgType: V2MsgTypeId, payload: unknown, streamId = 0, flags: number = V2Flags.NONE): readonly V2Frame[] {
    return this.sendMessage({
      channel: V2Channel.CONTROL,
      msgType,
      streamId,
      payload: encodeJsonPayload(payload),
      flags,
    })
  }

  sendStreamReset(streamId: number, code: string, message: string): void {
    this.sendControlJson(V2MsgType.STREAM_RESET, { code, message } satisfies V2StreamResetPayload, streamId, V2Flags.RST)
    this.clearStreamState(streamId)
  }

  reportStreamConsumed(streamId: number, bytes: number, forceFlush = false): void {
    if (this.state === 'closed' || bytes <= 0) return
    const pre = this.preCreditedBytes.get(streamId) ?? 0
    if (pre > 0) {
      const offset = Math.min(pre, bytes)
      if (pre - offset > 0) this.preCreditedBytes.set(streamId, pre - offset)
      else this.preCreditedBytes.delete(streamId)
      bytes -= offset
      if (bytes <= 0) return
    }
    this.creditReceived(streamId, bytes, forceFlush)
  }

  private creditReceived(streamId: number, bytes: number, forceFlush = false): void {
    if (this.state === 'closed' || bytes <= 0) return
    const next = (this.pendingReceiveCredit.get(streamId) ?? 0) + bytes
    if (forceFlush || next >= this.creditGrantThresholdBytes) {
      this.pendingReceiveCredit.set(streamId, 0)
      const totalGranted = (this.receiveGrantedTotals.get(streamId) ?? 0) + next
      this.receiveGrantedTotals.set(streamId, totalGranted)
      const payload: V2CreditGrantPayload = {
        streamId,
        grantBytes: next,
        ackSeq: this.lastReceivedSeq,
        totalGranted,
      }
      this.sendControlJson(V2MsgType.CREDIT_GRANT, payload, streamId)
    } else {
      this.pendingReceiveCredit.set(streamId, next)
    }
  }

  getReceiveCreditTotals(): Record<string, number> {
    for (const [streamId, pending] of this.pendingReceiveCredit) {
      if (pending > 0) {
        this.receiveGrantedTotals.set(streamId, (this.receiveGrantedTotals.get(streamId) ?? 0) + pending)
      }
    }
    this.pendingReceiveCredit.clear()
    const out: Record<string, number> = {}
    for (const [streamId, total] of this.receiveGrantedTotals) {
      if (total > 0) out[String(streamId)] = total
    }
    return out
  }

  applyPeerCreditTotals(totals: Record<string, number> | undefined): void {
    if (!totals || typeof totals !== 'object') return
    for (const [rawId, total] of Object.entries(totals)) {
      const streamId = Number(rawId)
      if (!Number.isInteger(streamId) || streamId <= 0 || typeof total !== 'number') continue
      this.scheduler.applyGrantTotal(streamId, total)
    }
    this.scheduleFlush()
    this.notifyWritable()
  }

  waitForStreamWritable(streamId: number, highWaterBytes = V2_DEFAULT_STREAM_HIGH_WATER_BYTES): Promise<boolean> {
    if (this.state === 'closed') return Promise.resolve(false)
    if (this.isStreamWritable(streamId, highWaterBytes)) return Promise.resolve(true)
    return new Promise<boolean>((resolve) => {
      this.writableWaiters.add({ streamId, highWaterBytes, resolve })
    })
  }

  private isStreamWritable(streamId: number, highWaterBytes: number): boolean {
    if (this.state === 'active') {
      return this.scheduler.streamQueuedBytes(streamId) < highWaterBytes
    }
    if (this.state === 'grace') {
      return this.replayBuffer.bytes < Math.floor(this.replayBuffer.maxBytes / 2)
    }
    return true
  }

  private notifyWritable(): void {
    if (this.writableWaiters.size === 0) return
    for (const waiter of [...this.writableWaiters]) {
      if (this.state === 'closed') {
        this.writableWaiters.delete(waiter)
        waiter.resolve(false)
        continue
      }
      if (this.isStreamWritable(waiter.streamId, waiter.highWaterBytes)) {
        this.writableWaiters.delete(waiter)
        waiter.resolve(true)
      }
    }
  }

  private releaseStreamWaiters(streamId: number): void {
    for (const waiter of [...this.writableWaiters]) {
      if (waiter.streamId === streamId) {
        this.writableWaiters.delete(waiter)
        waiter.resolve(false)
      }
    }
  }

  clearStreamState(streamId: number): void {
    this.scheduler.removeStream(streamId)
    this.reassembler.clearStream(streamId)
    this.pendingReceiveCredit.delete(streamId)
    this.receiveGrantedTotals.delete(streamId)
    this.preCreditedBytes.delete(streamId)
    this.releaseStreamWaiters(streamId)
  }

  async ping(timeoutMs = 5_000): Promise<V2PingPongPayload> {
    if (this.state !== 'active') {
      throw new Error('V2MuxSession: cannot ping while not active')
    }
    const ts = Date.now() + Math.random()
    const promise = new Promise<V2PingPongPayload>((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pongWaiters.delete(ts)
        reject(new Error('V2MuxSession: ping timeout'))
      }, timeoutMs)
      this.pongWaiters.set(ts, (pong) => {
        clearTimeout(timer)
        resolve(pong)
      })
    })
    this.sendControlJson(V2MsgType.PING, { ts, ackSeq: this.lastReceivedSeq } satisfies V2PingPongPayload)
    return promise
  }

  async goAway(reason: string, message?: string): Promise<void> {
    if (this.state === 'closed') return
    let sentGoAway = false
    if (this.transport && this.state === 'active') {
      try {
        const frame: V2Frame = {
          version: V2_VERSION,
          channel: V2Channel.CONTROL,
          flags: V2Flags.FIN,
          msgType: V2MsgType.GO_AWAY,
          streamId: 0,
          seq: 0,
          payload: encodeJsonPayload({ reason, message } satisfies V2GoAwayPayload),
        }
        await this.transport.write(encodeFrame(frame))
        sentGoAway = true
      } catch {
        // best-effort GoAway
      }
    }
    await this.close(reason, { graceful: sentGoAway })
  }

  async close(reason = 'closed', options?: { graceful?: boolean }): Promise<void> {
    if (this.state === 'closed') return
    this.state = 'closed'
    this.clearGraceTimer()
    const transport = this.transport
    this.transport = null
    this.transportGen += 1
    this.scheduler.clear()
    this.reassembler.clear()
    this.pendingReceiveCredit.clear()
    this.receiveGrantedTotals.clear()
    this.preCreditedBytes.clear()
    this.handshakeQueue = []
    this.replayQueue = []
    this.pongWaiters.clear()
    this.notifyWritable()

    if (transport) {
      try {
        if (!options?.graceful) {
          transport.abort?.(new Error(reason))
        }
        await transport.close()
      } catch {
        // ignore transport close error
      }
    }
    for (const listener of [...this.closeListeners]) {
      try {
        listener(reason)
      } catch {
        // ignore listener error
      }
    }
  }

  private handleTransportDrop(gen: number, reason: string): void {
    if (this.state === 'closed' || this.transportGen !== gen) return
    const dropped = this.transport
    this.transport = null
    this.transportGen += 1
    this.handshakeQueue = []
    this.replayQueue = []
    for (const frame of this.scheduler.drainAll()) {
      if (!isReplayableFrame(frame.channel, frame.msgType)) continue
      if (frame.seq > 0 || (frame.flags & V2Flags.REPLAYED) !== 0) continue
      const committed: V2Frame = { ...frame, seq: ++this.nextSeq }
      this.replayBuffer.push(committed)
      if (isFlowControlledFrame(frame.msgType)) {
        this.scheduler.chargeCredit(frame.streamId, frame.payload.byteLength)
      }
    }
    this.parser.reset()

    if (dropped) {
      void dropped.close().catch(() => {})
    }

    if (this.receivedGoAway) {
      void this.close(reason)
      return
    }

    this.state = 'grace'
    this.startGraceTimer()
    this.notifyWritable()
    for (const listener of [...this.graceListeners]) {
      try {
        listener(reason)
      } catch {
        // ignore
      }
    }
  }

  private startGraceTimer(): void {
    this.clearGraceTimer()
    this.graceTimer = setTimeout(() => {
      this.graceTimer = null
      if (this.state === 'grace') {
        void this.close('grace_ttl_expired')
      }
    }, this.graceTtlMs)
    this.graceTimer.unref?.()
  }

  private clearGraceTimer(): void {
    if (this.graceTimer) {
      clearTimeout(this.graceTimer)
      this.graceTimer = null
    }
  }

  private scheduleFlush(): void {
    if (this.flushScheduled || this.flushing) return
    this.flushScheduled = true
    queueMicrotask(() => {
      this.flushScheduled = false
      void this.flushLoop()
    })
  }

  private async flushLoop(): Promise<void> {
    if (this.flushing) return
    this.flushing = true
    try {
      while (this.state === 'active' && this.transport) {
        const dequeued =
          this.handshakeQueue.shift()
          ?? this.replayQueue.shift()
          ?? this.scheduler.dequeueNext()
        if (!dequeued) break
        const transport = this.transport
        const gen = this.transportGen

        let frame = dequeued
        if (
          isReplayableFrame(dequeued.channel, dequeued.msgType)
          && (dequeued.flags & V2Flags.REPLAYED) === 0
          && dequeued.seq === 0
        ) {
          frame = {
            ...dequeued,
            seq: ++this.nextSeq,
          }
          this.replayBuffer.push(frame)
        }

        const encoded = encodeFrame(frame)
        this.onFrameSent?.(frame)
        try {
          await transport.write(encoded)
        } catch (error) {
          this.handleTransportDrop(gen, error instanceof Error ? error.message : String(error))
          break
        }
        this.notifyWritable()
      }
    } finally {
      this.flushing = false
      this.notifyWritable()
      if (
        this.state === 'active'
        && this.transport
        && (this.handshakeQueue.length > 0 || this.replayQueue.length > 0 || this.scheduler.hasSendableFrame())
      ) {
        this.scheduleFlush()
      }
    }
  }

  private async readLoop(
    transport: V2ByteStream,
    gen: number,
    preBufferedFrames?: readonly V2Frame[],
  ): Promise<void> {
    try {
      if (preBufferedFrames && preBufferedFrames.length > 0) {
        for (const frame of preBufferedFrames) {
          if (this.state !== 'active' || this.transportGen !== gen) return
          await this.handleIncomingFrame(frame)
        }
      }
      while (this.state === 'active' && this.transportGen === gen) {
        const chunk = await transport.read()
        if (this.state !== 'active' || this.transportGen !== gen) return
        if (chunk === null) {
          this.handleTransportDrop(gen, 'transport_eof')
          return
        }
        const frames = this.parser.push(chunk)
        for (const frame of frames) {
          if (this.state !== 'active' || this.transportGen !== gen) return
          await this.handleIncomingFrame(frame)
        }
      }
    } catch (error) {
      if (error instanceof V2ProtocolError) {
        await this.goAway('protocol_error', error.message)
        return
      }
      this.handleTransportDrop(gen, error instanceof Error ? error.message : String(error))
    }
  }

  private async handleIncomingFrame(frame: V2Frame): Promise<void> {
    if (frame.seq > 0) {
      if (frame.seq <= this.lastReceivedSeq) {
        return
      }
      this.lastReceivedSeq = frame.seq
    }

    if (frame.channel === V2Channel.CONTROL) {
      switch (frame.msgType) {
        case V2MsgType.PING: {
          const ping = decodeJsonPayload<V2PingPongPayload>(frame.payload)
          if (typeof ping.ackSeq === 'number' && ping.ackSeq > 0) {
            this.replayBuffer.ack(ping.ackSeq)
          }
          this.sendControlJson(V2MsgType.PONG, {
            ts: ping.ts,
            ackSeq: this.lastReceivedSeq,
          } satisfies V2PingPongPayload)
          return
        }
        case V2MsgType.PONG: {
          const pong = decodeJsonPayload<V2PingPongPayload>(frame.payload)
          if (typeof pong.ackSeq === 'number' && pong.ackSeq > 0) {
            this.replayBuffer.ack(pong.ackSeq)
          }
          const waiter = this.pongWaiters.get(pong.ts)
          if (waiter) {
            this.pongWaiters.delete(pong.ts)
            waiter(pong)
          }
          return
        }
        case V2MsgType.CREDIT_GRANT: {
          const grant = decodeJsonPayload<V2CreditGrantPayload>(frame.payload)
          if (typeof grant.ackSeq === 'number' && grant.ackSeq > 0) {
            this.replayBuffer.ack(grant.ackSeq)
          }
          if (grant.streamId > 0 && typeof grant.totalGranted === 'number' && grant.totalGranted > 0) {
            this.scheduler.applyGrantTotal(grant.streamId, grant.totalGranted)
            this.scheduleFlush()
            this.notifyWritable()
          } else if (grant.streamId > 0 && grant.grantBytes > 0) {
            this.scheduler.grantCredit(grant.streamId, grant.grantBytes)
            this.scheduleFlush()
            this.notifyWritable()
          }
          return
        }
        case V2MsgType.GO_AWAY: {
          this.receivedGoAway = true
          const payload = frame.payload.byteLength > 0
            ? decodeJsonPayload<V2GoAwayPayload>(frame.payload)
            : { reason: 'go_away' }
          await this.close(`go_away:${payload.reason}`)
          return
        }
        case V2MsgType.REPLAY_RES: {
          return
        }
        case V2MsgType.STREAM_RESET: {
          this.clearStreamState(frame.streamId)
          await this.emitFrame(frame)
          return
        }
        default: {
          await this.emitFrame(frame)
          return
        }
      }
    }

    if (frame.channel === V2Channel.SERVE_EXT) {
      if (this.onServeExtFrame) {
        await this.onServeExtFrame(frame, this)
      } else {
        this.sendStreamReset(
          frame.streamId,
          'UNSUPPORTED_CHANNEL',
          'Channel 3 (Serve-Ext) has no registered handler',
        )
      }
      return
    }

    let delivered: V2Frame | null = frame
    if (
      frame.msgType !== V2MsgType.HTTP_REQ_DATA
      && frame.msgType !== V2MsgType.HTTP_RES_DATA
    ) {
      try {
        delivered = this.reassembler.push(frame)
      } catch (error) {
        if (error instanceof V2ProtocolError && error.code === 'MESSAGE_TOO_LARGE') {
          this.sendStreamReset(frame.streamId, 'MESSAGE_TOO_LARGE', error.message)
          await this.emitFrame({
            version: V2_VERSION,
            channel: V2Channel.CONTROL,
            flags: V2Flags.RST,
            msgType: V2MsgType.STREAM_RESET,
            streamId: frame.streamId,
            seq: 0,
            payload: encodeJsonPayload({ code: 'MESSAGE_TOO_LARGE', message: error.message } satisfies V2StreamResetPayload),
          })
          return
        }
        throw error
      }
      if (!delivered) {
        // Pre-credit fragments of > 512 KiB logical WS/HEAD messages so large messages never deadlock.
        if (isFlowControlledFrame(frame.msgType) && frame.payload.byteLength > 0) {
          this.preCreditedBytes.set(
            frame.streamId,
            (this.preCreditedBytes.get(frame.streamId) ?? 0) + frame.payload.byteLength,
          )
          this.creditReceived(frame.streamId, frame.payload.byteLength)
        }
        return
      }
    }

    await this.emitFrame(delivered)
  }

  private async emitFrame(frame: V2Frame): Promise<void> {
    for (const listener of [...this.frameListeners]) {
      await listener(frame)
    }
  }
}

export async function readFirstHandshakeFrame(
  transport: V2ByteStream,
  timeoutMs = 10_000,
): Promise<{ frame: V2Frame; extraFrames: V2Frame[]; parser: V2FrameParser }> {
  const parser = new V2FrameParser()
  const deadline = Date.now() + timeoutMs

  while (true) {
    const remaining = deadline - Date.now()
    if (remaining <= 0) {
      throw new V2ProtocolError('HANDSHAKE_TIMEOUT', 'Timed out waiting for v2 handshake frame')
    }
    const chunk = await new Promise<Uint8Array | null>((resolve, reject) => {
      const timer = setTimeout(() => {
        reject(new V2ProtocolError('HANDSHAKE_TIMEOUT', 'Timed out waiting for v2 handshake frame'))
      }, remaining)
      transport.read().then(
        (val) => {
          clearTimeout(timer)
          resolve(val)
        },
        (err) => {
          clearTimeout(timer)
          reject(err)
        },
      )
    })
    if (chunk === null) {
      throw new V2ProtocolError('HANDSHAKE_EOF', 'Transport closed before handshake completed')
    }
    const frames = parser.push(chunk)
    if (frames.length > 0) {
      const [first, ...rest] = frames
      return { frame: first!, extraFrames: rest, parser }
    }
  }
}

export interface V2SessionRegistryOptions {
  readonly protocol?: string
  readonly ringBufferBytes?: number
  readonly graceTtlMs?: number
  readonly schedulerOptions?: V2SchedulerOptions
  readonly handshakeTimeoutMs?: number
  readonly onSessionCreated?: (session: V2MuxSession) => void
  readonly onServeExtFrame?: (frame: V2Frame, session: V2MuxSession) => void | Promise<void>
}

export interface V2AcceptResult {
  readonly accepted: boolean
  readonly resumed?: boolean
  readonly negotiatedProtocol?: string
  readonly session?: V2MuxSession
  readonly resyncReason?: V2ResyncRequiredPayload['reason']
}

export class V2SessionRegistry {
  private readonly sessions = new Map<string, V2MuxSession>()
  private readonly options: V2SessionRegistryOptions

  constructor(options: V2SessionRegistryOptions = {}) {
    this.options = options
  }

  get activeSessionCount(): number {
    return this.sessions.size
  }

  getSession(resumeSessionId: string): V2MuxSession | undefined {
    return this.sessions.get(resumeSessionId)
  }

  listSessions(): V2MuxSession[] {
    return [...this.sessions.values()]
  }

  async acceptTransport(
    transport: V2ByteStream,
    callerIdentity: V2CallerIdentity,
    onSessionCreated?: (session: V2MuxSession) => void,
    negotiatedProtocol = this.options.protocol ?? V2_PROTOCOL_ID,
  ): Promise<V2AcceptResult> {
    let firstFrame: V2Frame
    let extraFrames: V2Frame[]
    let parser: V2FrameParser
    try {
      const result = await readFirstHandshakeFrame(transport, this.options.handshakeTimeoutMs ?? 10_000)
      firstFrame = result.frame
      extraFrames = result.extraFrames
      parser = result.parser
    } catch {
      await transport.close().catch(() => {})
      return { accepted: false }
    }

    if (firstFrame.channel !== V2Channel.CONTROL || firstFrame.msgType !== V2MsgType.HELLO) {
      await this.sendResyncAndClose(transport, 'unauthorized', 'First frame must be Control HELLO')
      return { accepted: false, resyncReason: 'unauthorized' }
    }

    let hello: V2HelloPayload
    try {
      hello = decodeJsonPayload<V2HelloPayload>(firstFrame.payload)
    } catch {
      await this.sendResyncAndClose(transport, 'unauthorized', 'Malformed HELLO payload')
      return { accepted: false, resyncReason: 'unauthorized' }
    }

    const effectiveProtocol = hello.protocol?.trim() || negotiatedProtocol

    if (hello.resumeSessionId) {
      const existing = this.sessions.get(hello.resumeSessionId)
      if (!existing || existing.currentState === 'closed') {
        await this.sendResyncAndClose(transport, 'session_expired', 'Session not found or grace period expired')
        return { accepted: false, resyncReason: 'session_expired' }
      }

      if (
        existing.callerIdentity.peerId !== callerIdentity.peerId
        || existing.callerIdentity.userId !== callerIdentity.userId
      ) {
        await this.sendResyncAndClose(transport, 'identity_mismatch', 'Caller identity does not match session owner')
        return { accepted: false, resyncReason: 'identity_mismatch' }
      }

      if (
        typeof hello.reconnectionToken !== 'string'
        || !constantTimeTokenEqual(hello.reconnectionToken, existing.reconnectionToken)
      ) {
        await this.sendResyncAndClose(transport, 'invalid_token', 'Invalid reconnectionToken')
        return { accepted: false, resyncReason: 'invalid_token' }
      }

      const clientLastReceivedSeq = typeof hello.lastReceivedSeq === 'number' ? hello.lastReceivedSeq : 0
      const replay = existing.prepareReplayFor(clientLastReceivedSeq)
      if (!replay.ok) {
        await this.sendResyncAndClose(
          transport,
          replay.reason,
          `Cannot replay from seq ${clientLastReceivedSeq} (evicted up to ${replay.evictedUpToSeq}, newest ${replay.newestSeq})`,
        )
        await existing.close(`resync_required:${replay.reason}`)
        return { accepted: false, resyncReason: replay.reason }
      }

      existing.applyPeerCreditTotals(hello.streamCredits)

      const ackFrame: V2Frame = {
        version: V2_VERSION,
        channel: V2Channel.CONTROL,
        flags: V2Flags.NONE,
        msgType: V2MsgType.HELLO_ACK,
        streamId: 0,
        seq: 0,
        payload: encodeJsonPayload({
          version: V2_VERSION,
          protocol: effectiveProtocol,
          resumed: true,
          resumeSessionId: existing.resumeSessionId,
          reconnectionToken: existing.reconnectionToken,
          initialStreamCredit: existing.scheduler.initialStreamCreditBytes,
          maxFrameBytes: V2_MAX_FRAME_PAYLOAD_BYTES,
          serverLastReceivedSeq: existing.peerLastReceivedSeq,
          graceTtlMs: existing.graceTtlMs,
          replayCount: replay.frames.length,
          streamCredits: existing.getReceiveCreditTotals(),
        } satisfies V2HelloAckPayload),
      }

      const replayResFrame: V2Frame = {
        version: V2_VERSION,
        channel: V2Channel.CONTROL,
        flags: V2Flags.NONE,
        msgType: V2MsgType.REPLAY_RES,
        streamId: 0,
        seq: 0,
        payload: encodeJsonPayload({
          fromSeq: replay.fromSeq,
          toSeq: replay.toSeq,
          count: replay.frames.length,
        } satisfies V2ReplayResPayload),
      }

      existing.attachTransport(transport, {
        initialControlFrames: [ackFrame, replayResFrame],
        replayFrames: replay.frames,
        preBufferedFrames: extraFrames,
        parser,
      })

      return { accepted: true, resumed: true, negotiatedProtocol: effectiveProtocol, session: existing }
    }

    const session = new V2MuxSession({
      role: 'server',
      callerIdentity,
      ringBufferBytes: this.options.ringBufferBytes ?? V2_DEFAULT_RING_BUFFER_BYTES,
      graceTtlMs: this.options.graceTtlMs ?? V2_DEFAULT_GRACE_TTL_MS,
      schedulerOptions: this.options.schedulerOptions,
      onServeExtFrame: this.options.onServeExtFrame,
    })

    this.sessions.set(session.resumeSessionId, session)
    session.onClose(() => {
      if (this.sessions.get(session.resumeSessionId) === session) {
        this.sessions.delete(session.resumeSessionId)
      }
    })

    this.options.onSessionCreated?.(session)
    onSessionCreated?.(session)

    const ackFrame: V2Frame = {
      version: V2_VERSION,
      channel: V2Channel.CONTROL,
      flags: V2Flags.NONE,
      msgType: V2MsgType.HELLO_ACK,
      streamId: 0,
      seq: 0,
      payload: encodeJsonPayload({
        version: V2_VERSION,
        protocol: effectiveProtocol,
        resumed: false,
        resumeSessionId: session.resumeSessionId,
        reconnectionToken: session.reconnectionToken,
        initialStreamCredit: session.scheduler.initialStreamCreditBytes,
        maxFrameBytes: V2_MAX_FRAME_PAYLOAD_BYTES,
        serverLastReceivedSeq: 0,
        graceTtlMs: session.graceTtlMs,
      } satisfies V2HelloAckPayload),
    }

    session.attachTransport(transport, {
      initialControlFrames: [ackFrame],
      preBufferedFrames: extraFrames,
      parser,
    })

    return { accepted: true, resumed: false, negotiatedProtocol: effectiveProtocol, session }
  }

  async revokePeer(peerId?: string, reason = 'access_revoked'): Promise<number> {
    const targets = [...this.sessions.values()].filter(
      (s) => !peerId || s.callerIdentity.peerId === peerId,
    )
    await Promise.all(targets.map((s) => s.goAway(reason)))
    return targets.length
  }

  async closeAll(reason = 'server_shutdown'): Promise<void> {
    await this.revokePeer(undefined, reason)
  }

  private async sendResyncAndClose(
    transport: V2ByteStream,
    reason: V2ResyncRequiredPayload['reason'],
    message: string,
  ): Promise<void> {
    try {
      const frame: V2Frame = {
        version: V2_VERSION,
        channel: V2Channel.CONTROL,
        flags: V2Flags.FIN,
        msgType: V2MsgType.RESYNC_REQUIRED,
        streamId: 0,
        seq: 0,
        payload: encodeJsonPayload({ reason, message } satisfies V2ResyncRequiredPayload),
      }
      await transport.write(encodeFrame(frame))
    } catch {
      // ignore
    }
    await transport.close().catch(() => {})
  }
}

export { isFlowControlledFrame, V2_INITIAL_STREAM_CREDIT_BYTES }
