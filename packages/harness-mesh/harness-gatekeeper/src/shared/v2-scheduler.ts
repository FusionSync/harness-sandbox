import {
  V2Channel,
  V2Flags,
  V2_INITIAL_STREAM_CREDIT_BYTES,
  isFlowControlledFrame,
  type V2Frame,
} from './v2-protocol'

export interface V2SchedulerOptions {
  readonly initialStreamCreditBytes?: number
  readonly p1QuantumFrames?: number
  readonly p1QuantumBytes?: number
  readonly p2QuantumFrames?: number
  readonly p2QuantumBytes?: number
}

interface StreamQueue {
  readonly streamId: number
  readonly frames: V2Frame[]
  head: number
}

export class V2PriorityScheduler {
  readonly initialStreamCreditBytes: number
  private readonly p1QuantumFrames: number
  private readonly p1QuantumBytes: number
  private readonly p2QuantumFrames: number
  private readonly p2QuantumBytes: number

  private readonly p0Queue: V2Frame[] = []
  private p0Head = 0

  private readonly p1Streams = new Map<number, StreamQueue>()
  private readonly p1Order: number[] = []
  private p1Cursor = 0
  private p1TurnStreamId: number | null = null
  private p1TurnFrames = 0
  private p1TurnBytes = 0
  private p1RoundStreamsServed = 0

  private readonly p2Streams = new Map<number, StreamQueue>()
  private readonly p2Order: number[] = []
  private p2Cursor = 0

  private readonly streamCredits = new Map<number, number>()
  private readonly grantedTotals = new Map<number, number>()
  private readonly queuedBytes = new Map<number, number>()
  private totalQueued = 0
  private pendingP2Allowance = 0

  constructor(options: V2SchedulerOptions = {}) {
    this.initialStreamCreditBytes = options.initialStreamCreditBytes ?? V2_INITIAL_STREAM_CREDIT_BYTES
    this.p1QuantumFrames = options.p1QuantumFrames ?? 4
    this.p1QuantumBytes = options.p1QuantumBytes ?? 256 * 1024
    this.p2QuantumFrames = options.p2QuantumFrames ?? 1
    this.p2QuantumBytes = options.p2QuantumBytes ?? 64 * 1024
  }

  initStream(streamId: number, initialCredit = this.initialStreamCreditBytes): void {
    if (!this.streamCredits.has(streamId)) {
      this.streamCredits.set(streamId, initialCredit)
    }
  }

  getStreamCredit(streamId: number): number {
    return this.streamCredits.get(streamId) ?? this.initialStreamCreditBytes
  }

  grantCredit(streamId: number, grantBytes: number): number {
    if (!Number.isFinite(grantBytes) || grantBytes <= 0) {
      return this.getStreamCredit(streamId)
    }
    const delta = Math.floor(grantBytes)
    const next = this.getStreamCredit(streamId) + delta
    this.streamCredits.set(streamId, next)
    this.grantedTotals.set(streamId, (this.grantedTotals.get(streamId) ?? 0) + delta)
    return next
  }

  applyGrantTotal(streamId: number, totalGranted: number): number {
    if (!Number.isFinite(totalGranted) || totalGranted <= 0) return this.getStreamCredit(streamId)
    const known = this.grantedTotals.get(streamId) ?? 0
    const total = Math.floor(totalGranted)
    if (total <= known) return this.getStreamCredit(streamId)
    const next = this.getStreamCredit(streamId) + (total - known)
    this.streamCredits.set(streamId, next)
    this.grantedTotals.set(streamId, total)
    return next
  }

  getGrantedTotal(streamId: number): number {
    return this.grantedTotals.get(streamId) ?? 0
  }

  chargeCredit(streamId: number, bytes: number): void {
    if (bytes <= 0 || streamId <= 0) return
    this.streamCredits.set(streamId, this.getStreamCredit(streamId) - bytes)
  }

  streamQueuedBytes(streamId: number): number {
    return this.queuedBytes.get(streamId) ?? 0
  }

  get totalQueuedBytes(): number {
    return this.totalQueued
  }

  hasQueuedFrames(streamId: number): boolean {
    const q = this.p1Streams.get(streamId) ?? this.p2Streams.get(streamId)
    return Boolean(q && q.head < q.frames.length)
  }

  drainAll(): V2Frame[] {
    const out: V2Frame[] = []
    for (let i = this.p0Head; i < this.p0Queue.length; i++) out.push(this.p0Queue[i]!)
    for (const streamId of this.p1Order) {
      const q = this.p1Streams.get(streamId)
      if (!q) continue
      for (let i = q.head; i < q.frames.length; i++) out.push(q.frames[i]!)
    }
    for (const streamId of this.p2Order) {
      const q = this.p2Streams.get(streamId)
      if (!q) continue
      for (let i = q.head; i < q.frames.length; i++) out.push(q.frames[i]!)
    }
    this.clear()
    return out
  }

  removeStream(streamId: number): void {
    this.streamCredits.delete(streamId)
    this.grantedTotals.delete(streamId)
    const queued = this.queuedBytes.get(streamId) ?? 0
    this.totalQueued = Math.max(0, this.totalQueued - queued)
    this.queuedBytes.delete(streamId)
    this.deleteStreamQueue(this.p1Streams, this.p1Order, streamId)
    this.deleteStreamQueue(this.p2Streams, this.p2Order, streamId)
    if (this.p1TurnStreamId === streamId) {
      this.p1TurnStreamId = null
      this.p1TurnFrames = 0
      this.p1TurnBytes = 0
    }
  }

  enqueue(frame: V2Frame): void {
    if (frame.channel === V2Channel.CONTROL) {
      this.p0Queue.push(frame)
      return
    }
    if (frame.streamId > 0 && !this.streamCredits.has(frame.streamId)) {
      this.streamCredits.set(frame.streamId, this.initialStreamCreditBytes)
    }
    if (frame.channel === V2Channel.DSH_NATIVE) {
      this.pushStreamFrame(this.p1Streams, this.p1Order, frame)
      return
    }
    this.pushStreamFrame(this.p2Streams, this.p2Order, frame)
  }

  hasSendableFrame(): boolean {
    if (this.p0Head < this.p0Queue.length) return true
    if (this.hasCreditReadyInTier(this.p1Streams, this.p1Order)) return true
    if (this.hasCreditReadyInTier(this.p2Streams, this.p2Order)) return true
    return false
  }

  pendingCount(): number {
    let total = this.p0Queue.length - this.p0Head
    for (const q of this.p1Streams.values()) total += q.frames.length - q.head
    for (const q of this.p2Streams.values()) total += q.frames.length - q.head
    return total
  }

  isStreamBlocked(streamId: number): boolean {
    const q = this.p1Streams.get(streamId) ?? this.p2Streams.get(streamId)
    if (!q || q.head >= q.frames.length) return false
    const frame = q.frames[q.head]!
    return !this.canSendFrame(frame)
  }

  dequeueNext(): V2Frame | null {
    if (this.p0Head < this.p0Queue.length) {
      const frame = this.p0Queue[this.p0Head]!
      this.p0Head += 1
      if (this.p0Head > 64 && this.p0Head * 2 >= this.p0Queue.length) {
        this.p0Queue.splice(0, this.p0Head)
        this.p0Head = 0
      } else if (this.p0Head === this.p0Queue.length) {
        this.p0Queue.length = 0
        this.p0Head = 0
      }
      return frame
    }

    if (this.pendingP2Allowance > 0) {
      const p2Frame = this.dequeueP2()
      if (p2Frame) {
        this.pendingP2Allowance -= 1
        return p2Frame
      }
      this.pendingP2Allowance = 0
    }

    const p1Frame = this.dequeueP1()
    if (p1Frame) {
      return p1Frame
    }

    return this.dequeueP2()
  }

  clear(): void {
    this.queuedBytes.clear()
    this.totalQueued = 0
    this.p0Queue.length = 0
    this.p0Head = 0
    this.p1Streams.clear()
    this.p1Order.length = 0
    this.p1Cursor = 0
    this.p1TurnStreamId = null
    this.p1TurnFrames = 0
    this.p1TurnBytes = 0
    this.p1RoundStreamsServed = 0
    this.p2Streams.clear()
    this.p2Order.length = 0
    this.p2Cursor = 0
    this.pendingP2Allowance = 0
  }

  private pushStreamFrame(map: Map<number, StreamQueue>, order: number[], frame: V2Frame): void {
    let q = map.get(frame.streamId)
    if (!q) {
      q = { streamId: frame.streamId, frames: [], head: 0 }
      map.set(frame.streamId, q)
      order.push(frame.streamId)
    }
    q.frames.push(frame)
    const bytes = frame.payload.byteLength
    if (bytes > 0) {
      this.queuedBytes.set(frame.streamId, (this.queuedBytes.get(frame.streamId) ?? 0) + bytes)
      this.totalQueued += bytes
    }
  }

  private deleteStreamQueue(map: Map<number, StreamQueue>, order: number[], streamId: number): void {
    if (!map.delete(streamId)) return
    const idx = order.indexOf(streamId)
    if (idx >= 0) {
      order.splice(idx, 1)
    }
  }

  private canSendFrame(frame: V2Frame): boolean {
    if (!isFlowControlledFrame(frame.msgType)) return true
    if (frame.payload.byteLength === 0) return true
    if ((frame.flags & V2Flags.REPLAYED) !== 0) return true
    return this.getStreamCredit(frame.streamId) >= frame.payload.byteLength
  }

  private consumeCredit(frame: V2Frame): void {
    if (!isFlowControlledFrame(frame.msgType)) return
    if (frame.payload.byteLength === 0) return
    if ((frame.flags & V2Flags.REPLAYED) !== 0) return
    const current = this.getStreamCredit(frame.streamId)
    this.streamCredits.set(frame.streamId, current - frame.payload.byteLength)
  }

  private hasCreditReadyInTier(map: Map<number, StreamQueue>, order: number[]): boolean {
    for (const streamId of order) {
      const q = map.get(streamId)
      if (!q || q.head >= q.frames.length) continue
      if (this.canSendFrame(q.frames[q.head]!)) return true
    }
    return false
  }

  private popFromQueue(map: Map<number, StreamQueue>, order: number[], streamId: number): V2Frame {
    const q = map.get(streamId)!
    const frame = q.frames[q.head]!
    q.head += 1
    const bytes = frame.payload.byteLength
    if (bytes > 0) {
      const remaining = (this.queuedBytes.get(streamId) ?? 0) - bytes
      if (remaining > 0) this.queuedBytes.set(streamId, remaining)
      else this.queuedBytes.delete(streamId)
      this.totalQueued = Math.max(0, this.totalQueued - bytes)
    }
    if (q.head >= q.frames.length) {
      map.delete(streamId)
      const idx = order.indexOf(streamId)
      if (idx >= 0) {
        order.splice(idx, 1)
      }
    } else if (q.head > 64 && q.head * 2 >= q.frames.length) {
      q.frames.splice(0, q.head)
      q.head = 0
    }
    this.consumeCredit(frame)
    return frame
  }

  private dequeueP1(): V2Frame | null {
    if (this.p1Order.length === 0) {
      this.p1TurnStreamId = null
      this.p1TurnFrames = 0
      this.p1TurnBytes = 0
      return null
    }

    if (this.p1TurnStreamId !== null) {
      const q = this.p1Streams.get(this.p1TurnStreamId)
      const withinQuantum =
        this.p1TurnFrames < this.p1QuantumFrames && this.p1TurnBytes < this.p1QuantumBytes
      if (q && q.head < q.frames.length && withinQuantum && this.canSendFrame(q.frames[q.head]!)) {
        const frame = this.popFromQueue(this.p1Streams, this.p1Order, this.p1TurnStreamId)
        this.p1TurnFrames += 1
        this.p1TurnBytes += frame.payload.byteLength
        if (!this.p1Streams.has(this.p1TurnStreamId)) {
          this.finishP1StreamTurn()
        }
        return frame
      }
      this.finishP1StreamTurn()
    }

    const totalStreams = this.p1Order.length
    if (totalStreams === 0) return null
    if (this.p1Cursor >= totalStreams) this.p1Cursor = 0

    for (let tried = 0; tried < totalStreams; tried++) {
      const idx = (this.p1Cursor + tried) % this.p1Order.length
      const streamId = this.p1Order[idx]!
      const q = this.p1Streams.get(streamId)
      if (!q || q.head >= q.frames.length) continue
      if (!this.canSendFrame(q.frames[q.head]!)) continue

      this.p1Cursor = (idx + 1) % Math.max(1, this.p1Order.length)
      const frame = this.popFromQueue(this.p1Streams, this.p1Order, streamId)
      if (this.p1Streams.has(streamId)) {
        this.p1TurnStreamId = streamId
        this.p1TurnFrames = 1
        this.p1TurnBytes = frame.payload.byteLength
      } else {
        this.finishP1StreamTurn()
      }
      return frame
    }
    return null
  }

  private finishP1StreamTurn(): void {
    this.p1TurnStreamId = null
    this.p1TurnFrames = 0
    this.p1TurnBytes = 0
    this.p1RoundStreamsServed += 1
    if (
      this.p1RoundStreamsServed >= Math.max(1, this.p1Order.length)
      && this.hasCreditReadyInTier(this.p2Streams, this.p2Order)
    ) {
      this.p1RoundStreamsServed = 0
      this.pendingP2Allowance = this.p2QuantumFrames
    }
  }

  private dequeueP2(): V2Frame | null {
    const total = this.p2Order.length
    if (total === 0) return null
    if (this.p2Cursor >= total) this.p2Cursor = 0

    for (let tried = 0; tried < total; tried++) {
      const idx = (this.p2Cursor + tried) % this.p2Order.length
      const streamId = this.p2Order[idx]!
      const q = this.p2Streams.get(streamId)
      if (!q || q.head >= q.frames.length) continue
      const candidate = q.frames[q.head]!
      if (!this.canSendFrame(candidate)) continue
      this.p2Cursor = (idx + 1) % Math.max(1, this.p2Order.length)
      return this.popFromQueue(this.p2Streams, this.p2Order, streamId)
    }
    return null
  }
}
