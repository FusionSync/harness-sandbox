import { V2_DEFAULT_RING_BUFFER_BYTES, V2_HEADER_BYTES, type V2Frame } from './v2-protocol'

export interface V2RingBufferEntry {
  readonly seq: number
  readonly frame: V2Frame
  readonly byteSize: number
}

export type V2ReplayRangeResult =
  | {
      readonly ok: true
      readonly frames: readonly V2Frame[]
      readonly fromSeq: number
      readonly toSeq: number
    }
  | {
      readonly ok: false
      readonly reason: 'ring_buffer_overflow' | 'seq_ahead'
      readonly evictedUpToSeq: number
      readonly newestSeq: number
    }

export class V2ReplayRingBuffer {
  readonly maxBytes: number
  private readonly entries: V2RingBufferEntry[] = []
  private headIndex = 0
  private totalBytes = 0
  private newestSeq = 0
  private evictedUpToSeq = 0
  private ackedSeq = 0

  constructor(maxBytes = V2_DEFAULT_RING_BUFFER_BYTES) {
    if (!Number.isFinite(maxBytes) || maxBytes <= 0) {
      throw new Error(`V2ReplayRingBuffer: maxBytes must be > 0, got ${String(maxBytes)}`)
    }
    this.maxBytes = maxBytes
  }

  get bytes(): number {
    return this.totalBytes
  }

  get size(): number {
    return this.entries.length - this.headIndex
  }

  get latestSeq(): number {
    return this.newestSeq
  }

  get oldestAvailableSeq(): number {
    if (this.headIndex >= this.entries.length) return this.newestSeq + 1
    return this.entries[this.headIndex]!.seq
  }

  get floorSeq(): number {
    return Math.max(this.evictedUpToSeq, this.ackedSeq)
  }

  push(frame: V2Frame): void {
    if (frame.seq <= 0) return
    if (frame.seq <= this.newestSeq) {
      throw new Error(`V2ReplayRingBuffer: non-monotonic seq ${frame.seq} <= ${this.newestSeq}`)
    }
    const copiedPayload = frame.payload.byteLength > 0 ? Uint8Array.from(frame.payload) : new Uint8Array(0)
    const storedFrame: V2Frame = {
      ...frame,
      payload: copiedPayload,
    }
    const byteSize = V2_HEADER_BYTES + copiedPayload.byteLength
    this.newestSeq = frame.seq

    if (byteSize > this.maxBytes) {
      this.entries.length = 0
      this.headIndex = 0
      this.totalBytes = 0
      this.evictedUpToSeq = frame.seq
      return
    }

    this.entries.push({ seq: frame.seq, frame: storedFrame, byteSize })
    this.totalBytes += byteSize

    while (this.totalBytes > this.maxBytes && this.headIndex < this.entries.length) {
      const evicted = this.entries[this.headIndex]!
      this.headIndex += 1
      this.totalBytes -= evicted.byteSize
      if (evicted.seq > this.evictedUpToSeq) {
        this.evictedUpToSeq = evicted.seq
      }
    }
    this.maybeCompact()
  }

  ack(ackSeq: number): number {
    if (ackSeq <= this.ackedSeq) return 0
    this.ackedSeq = Math.min(ackSeq, this.newestSeq)
    let pruned = 0
    while (this.headIndex < this.entries.length && this.entries[this.headIndex]!.seq <= this.ackedSeq) {
      const entry = this.entries[this.headIndex]!
      this.headIndex += 1
      this.totalBytes -= entry.byteSize
      pruned += 1
    }
    this.maybeCompact()
    return pruned
  }

  getReplayRange(lastReceivedSeq: number): V2ReplayRangeResult {
    if (!Number.isInteger(lastReceivedSeq) || lastReceivedSeq < 0) {
      return {
        ok: false,
        reason: 'seq_ahead',
        evictedUpToSeq: this.floorSeq,
        newestSeq: this.newestSeq,
      }
    }
    if (lastReceivedSeq > this.newestSeq) {
      return {
        ok: false,
        reason: 'seq_ahead',
        evictedUpToSeq: this.floorSeq,
        newestSeq: this.newestSeq,
      }
    }
    if (lastReceivedSeq === this.newestSeq) {
      return {
        ok: true,
        frames: [],
        fromSeq: this.newestSeq + 1,
        toSeq: this.newestSeq,
      }
    }
    if (lastReceivedSeq < this.floorSeq) {
      return {
        ok: false,
        reason: 'ring_buffer_overflow',
        evictedUpToSeq: this.floorSeq,
        newestSeq: this.newestSeq,
      }
    }

    const frames: V2Frame[] = []
    for (let i = this.headIndex; i < this.entries.length; i++) {
      const entry = this.entries[i]!
      if (entry.seq > lastReceivedSeq) {
        frames.push(entry.frame)
      }
    }
    const expectedCount = this.newestSeq - lastReceivedSeq
    if (frames.length !== expectedCount) {
      return {
        ok: false,
        reason: 'ring_buffer_overflow',
        evictedUpToSeq: this.floorSeq,
        newestSeq: this.newestSeq,
      }
    }
    return {
      ok: true,
      frames,
      fromSeq: lastReceivedSeq + 1,
      toSeq: this.newestSeq,
    }
  }

  clear(): void {
    this.entries.length = 0
    this.headIndex = 0
    this.totalBytes = 0
  }

  private maybeCompact(): void {
    if (this.headIndex > 256 && this.headIndex * 2 >= this.entries.length) {
      this.entries.splice(0, this.headIndex)
      this.headIndex = 0
    } else if (this.headIndex === this.entries.length && this.entries.length > 0) {
      this.entries.length = 0
      this.headIndex = 0
    }
  }
}
