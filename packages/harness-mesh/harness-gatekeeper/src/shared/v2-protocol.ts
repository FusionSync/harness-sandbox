/**
 * Harness Mesh v2 Binary Framing Protocol.
 *
 * Fixed 16-byte Big-Endian header:
 *   Bytes  0..1  (uint16 BE): Magic = 0x444E ("DN")
 *   Byte   2     (uint8)    : (Version << 4) | (Channel & 0x0F)
 *                             Version = 2, Channel = 1 (Control) | 2 (DSH-Native) | 3 (Serve-Ext)
 *   Byte   3     (uint8)    : Flags (SYN=0x01, FIN=0x02, RST=0x04, REPLAYED=0x08, MORE=0x10)
 *   Byte   4     (uint8)    : MsgType
 *   Bytes  5..7  (uint24 BE): PayloadLength (0 .. 65536)
 *   Bytes  8..11 (uint32 BE): StreamId (0 for connection-level Control frames)
 *   Bytes 12..15 (uint32 BE): Seq (monotonic replayable sequence; 0 for non-replayable control frames)
 */

import { HARNESS_DSH_PROTOCOL_V2 } from '../../../harness-shared/src/index'

export const V2_PROTOCOL_ID = HARNESS_DSH_PROTOCOL_V2
export const V2_MAGIC = 0x444e // "DN"
export const V2_VERSION = 2
export const V2_HEADER_BYTES = 16
export const V2_MAX_FRAME_PAYLOAD_BYTES = 65_536 // 64 KiB
export const V2_INITIAL_STREAM_CREDIT_BYTES = 524_288 // 512 KiB
export const V2_DEFAULT_RING_BUFFER_BYTES = 8 * 1024 * 1024 // 8 MiB
export const V2_DEFAULT_GRACE_TTL_MS = 15 * 60 * 1000 // 15 minutes
export const V2_MAX_REASSEMBLED_MESSAGE_BYTES = 32 * 1024 * 1024 // 32 MiB
export const V2_DEFAULT_STREAM_HIGH_WATER_BYTES = 1024 * 1024 // 1 MiB

/**
 * Builds the deduplicated ordered list of protocol identifiers for dual-name negotiation:
 * preferred `harness.dsh.v2` first, followed by any configured compatibility aliases
 * (from options or `HARNESS_GATEKEEPER_PROTOCOL_ALIASES` comma-separated env).
 */
export function resolveNegotiatedProtocols(
  primary = V2_PROTOCOL_ID,
  aliases?: readonly string[],
  env: NodeJS.ProcessEnv = process.env,
): string[] {
  const out: string[] = []
  const push = (raw: string | undefined) => {
    const trimmed = raw?.trim()
    if (trimmed && !out.includes(trimmed)) {
      out.push(trimmed)
    }
  }
  push(primary)
  if (aliases) {
    for (const alias of aliases) push(alias)
  }
  const envAliases = env.HARNESS_GATEKEEPER_PROTOCOL_ALIASES
  if (typeof envAliases === 'string' && envAliases.trim()) {
    for (const item of envAliases.split(',')) push(item)
  }
  return out
}

export const V2Channel = {
  CONTROL: 1,
  DSH_NATIVE: 2,
  SERVE_EXT: 3,
} as const

export type V2ChannelId = (typeof V2Channel)[keyof typeof V2Channel]

export const V2Flags = {
  NONE: 0x00,
  SYN: 0x01,
  FIN: 0x02,
  RST: 0x04,
  REPLAYED: 0x08,
  /** Set when more fragments follow for the same logical message (> 64 KiB). */
  MORE: 0x10,
} as const

export const V2MsgType = {
  // Channel 1 — Control (P0)
  HELLO: 0x01,
  HELLO_ACK: 0x02,
  PING: 0x03,
  PONG: 0x04,
  CREDIT_GRANT: 0x05,
  REPLAY_REQ: 0x06,
  REPLAY_RES: 0x07,
  RESYNC_REQUIRED: 0x08,
  STREAM_RESET: 0x09,
  GO_AWAY: 0x0a,

  // Channel 2 — DSH-Native (P1): Virtual HTTP & Virtual WebSocket
  HTTP_REQ_HEAD: 0x20,
  HTTP_REQ_DATA: 0x21,
  HTTP_RES_HEAD: 0x22,
  HTTP_RES_DATA: 0x23,
  WS_OPEN: 0x30,
  WS_OPEN_ACK: 0x31,
  WS_TEXT: 0x32,
  WS_BINARY: 0x33,
  WS_CLOSE: 0x34,
  WS_PING: 0x35,
  WS_PONG: 0x36,

  // Channel 3 — Serve-Ext (P2)
  EXT_OPEN: 0x40,
  EXT_DATA: 0x41,
  EXT_CLOSE: 0x42,
} as const

export type V2MsgTypeId = (typeof V2MsgType)[keyof typeof V2MsgType]

export interface V2Frame {
  readonly version: number
  readonly channel: V2ChannelId
  readonly flags: number
  readonly msgType: V2MsgTypeId
  readonly streamId: number
  readonly seq: number
  readonly payload: Uint8Array
}

export interface V2HelloPayload {
  readonly version: number
  readonly protocol?: string
  readonly resumeSessionId?: string
  readonly reconnectionToken?: string
  readonly lastReceivedSeq?: number
  readonly clientId?: string
  readonly streamCredits?: Record<string, number>
}

export interface V2HelloAckPayload {
  readonly version: number
  readonly protocol?: string
  readonly resumed: boolean
  readonly resumeSessionId: string
  readonly reconnectionToken: string
  readonly initialStreamCredit: number
  readonly maxFrameBytes: number
  readonly serverLastReceivedSeq: number
  readonly graceTtlMs: number
  readonly replayCount?: number
  readonly streamCredits?: Record<string, number>
}

export interface V2PingPongPayload {
  readonly ts: number
  readonly ackSeq: number
}

export interface V2CreditGrantPayload {
  readonly streamId: number
  readonly grantBytes: number
  readonly ackSeq: number
  readonly totalGranted?: number
}

export interface V2ReplayReqPayload {
  readonly resumeSessionId: string
  readonly reconnectionToken: string
  readonly lastReceivedSeq: number
}

export interface V2ReplayResPayload {
  readonly fromSeq: number
  readonly toSeq: number
  readonly count: number
}

export interface V2ResyncRequiredPayload {
  readonly reason:
    | 'session_not_found'
    | 'session_expired'
    | 'invalid_token'
    | 'identity_mismatch'
    | 'ring_buffer_overflow'
    | 'seq_ahead'
    | 'unauthorized'
  readonly message: string
}

export interface V2StreamResetPayload {
  readonly code: string
  readonly message: string
}

export interface V2GoAwayPayload {
  readonly reason: string
  readonly message?: string
}

export interface V2HttpReqHeadPayload {
  readonly method: string
  readonly path: string
  readonly headers: Record<string, string | string[]>
}

export interface V2HttpResHeadPayload {
  readonly status: number
  readonly statusText?: string
  readonly headers: Record<string, string | string[]>
}

export interface V2WsOpenPayload {
  readonly path: string
  readonly headers?: Record<string, string | string[]>
  readonly protocols?: string[]
}

export interface V2WsOpenAckPayload {
  readonly accepted: boolean
  readonly status?: number
  readonly protocol?: string
  readonly error?: string
}

export interface V2WsClosePayload {
  readonly code: number
  readonly reason: string
}

export class V2ProtocolError extends Error {
  readonly code: string

  constructor(code: string, message: string) {
    super(message)
    this.name = 'V2ProtocolError'
    this.code = code
  }
}

const textEncoder = new TextEncoder()
const textDecoder = new TextDecoder()

export function encodeJsonPayload(value: unknown): Uint8Array {
  return textEncoder.encode(JSON.stringify(value))
}

export function decodeJsonPayload<T = unknown>(payload: Uint8Array): T {
  if (payload.byteLength === 0) {
    throw new V2ProtocolError('EMPTY_JSON_PAYLOAD', 'Expected non-empty JSON payload')
  }
  try {
    return JSON.parse(textDecoder.decode(payload)) as T
  } catch (error) {
    throw new V2ProtocolError(
      'INVALID_JSON_PAYLOAD',
      `Failed to parse JSON frame payload: ${error instanceof Error ? error.message : String(error)}`,
    )
  }
}

export function isReplayableFrame(channel: V2ChannelId, msgType: V2MsgTypeId): boolean {
  if (channel === V2Channel.CONTROL) {
    return msgType === V2MsgType.STREAM_RESET
  }
  return true
}

export function isFlowControlledFrame(msgType: V2MsgTypeId): boolean {
  return (
    msgType === V2MsgType.HTTP_REQ_DATA
    || msgType === V2MsgType.HTTP_RES_DATA
    || msgType === V2MsgType.WS_TEXT
    || msgType === V2MsgType.WS_BINARY
    || msgType === V2MsgType.EXT_DATA
  )
}

export function isValidChannel(channel: number): channel is V2ChannelId {
  return channel === V2Channel.CONTROL || channel === V2Channel.DSH_NATIVE || channel === V2Channel.SERVE_EXT
}

export function encodeFrame(frame: Omit<V2Frame, 'version'> & { version?: number }): Uint8Array {
  const version = frame.version ?? V2_VERSION
  const payload = frame.payload
  const payloadLen = payload.byteLength

  if (version !== V2_VERSION) {
    throw new V2ProtocolError('UNSUPPORTED_VERSION', `Unsupported v2 frame version: ${version}`)
  }
  if (!isValidChannel(frame.channel)) {
    throw new V2ProtocolError('INVALID_CHANNEL', `Invalid channel id: ${String(frame.channel)}`)
  }
  if (payloadLen > V2_MAX_FRAME_PAYLOAD_BYTES) {
    throw new V2ProtocolError(
      'PAYLOAD_TOO_LARGE',
      `Frame payload ${payloadLen} exceeds max ${V2_MAX_FRAME_PAYLOAD_BYTES} bytes`,
    )
  }

  const out = Buffer.allocUnsafe(V2_HEADER_BYTES + payloadLen)
  out.writeUInt16BE(V2_MAGIC, 0)
  out[2] = ((version & 0x0f) << 4) | (frame.channel & 0x0f)
  out[3] = frame.flags & 0xff
  out[4] = frame.msgType & 0xff
  out[5] = (payloadLen >>> 16) & 0xff
  out[6] = (payloadLen >>> 8) & 0xff
  out[7] = payloadLen & 0xff
  out.writeUInt32BE(frame.streamId >>> 0, 8)
  out.writeUInt32BE(frame.seq >>> 0, 12)
  if (payloadLen > 0) {
    out.set(payload, V2_HEADER_BYTES)
  }
  return out
}

export function decodeHeader(buf: Uint8Array, offset = 0): {
  version: number
  channel: V2ChannelId
  flags: number
  msgType: V2MsgTypeId
  payloadLength: number
  streamId: number
  seq: number
} {
  if (buf.byteLength - offset < V2_HEADER_BYTES) {
    throw new V2ProtocolError('SHORT_HEADER', 'Buffer shorter than 16-byte header')
  }
  const view = Buffer.isBuffer(buf)
    ? buf
    : Buffer.from(buf.buffer, buf.byteOffset, buf.byteLength)

  const magic = view.readUInt16BE(offset)
  if (magic !== V2_MAGIC) {
    throw new V2ProtocolError('BAD_MAGIC', `Invalid frame magic 0x${magic.toString(16)}`)
  }
  const verChan = view[offset + 2]!
  const version = (verChan >>> 4) & 0x0f
  const channel = verChan & 0x0f
  if (version !== V2_VERSION) {
    throw new V2ProtocolError('UNSUPPORTED_VERSION', `Unsupported v2 frame version: ${version}`)
  }
  if (!isValidChannel(channel)) {
    throw new V2ProtocolError('INVALID_CHANNEL', `Invalid channel id: ${channel}`)
  }
  const flags = view[offset + 3]!
  const msgType = view[offset + 4]! as V2MsgTypeId
  const payloadLength = (view[offset + 5]! << 16) | (view[offset + 6]! << 8) | view[offset + 7]!
  if (payloadLength > V2_MAX_FRAME_PAYLOAD_BYTES) {
    throw new V2ProtocolError(
      'PAYLOAD_TOO_LARGE',
      `Frame payload length ${payloadLength} exceeds max ${V2_MAX_FRAME_PAYLOAD_BYTES}`,
    )
  }
  const streamId = view.readUInt32BE(offset + 8)
  const seq = view.readUInt32BE(offset + 12)
  return { version, channel, flags, msgType, payloadLength, streamId, seq }
}

export function chunkPayloadToFrames(params: {
  channel: V2ChannelId
  msgType: V2MsgTypeId
  streamId: number
  payload: Uint8Array
  flags?: number
  maxChunkBytes?: number
  nextSeq?: () => number
}): V2Frame[] {
  const maxChunk = Math.min(params.maxChunkBytes ?? V2_MAX_FRAME_PAYLOAD_BYTES, V2_MAX_FRAME_PAYLOAD_BYTES)
  const baseFlags = (params.flags ?? V2Flags.NONE) & ~V2Flags.MORE
  const payload = params.payload
  const getSeq = params.nextSeq ?? (() => 0)

  if (payload.byteLength <= maxChunk) {
    return [
      {
        version: V2_VERSION,
        channel: params.channel,
        flags: baseFlags,
        msgType: params.msgType,
        streamId: params.streamId,
        seq: getSeq(),
        payload,
      },
    ]
  }

  const frames: V2Frame[] = []
  let offset = 0
  while (offset < payload.byteLength) {
    const end = Math.min(offset + maxChunk, payload.byteLength)
    const isLast = end >= payload.byteLength
    const isFirst = offset === 0
    let frameFlags = 0
    if (isFirst && (baseFlags & V2Flags.SYN)) frameFlags |= V2Flags.SYN
    if (baseFlags & V2Flags.REPLAYED) frameFlags |= V2Flags.REPLAYED
    if (isLast) {
      frameFlags |= baseFlags & ~V2Flags.SYN
    } else {
      frameFlags |= V2Flags.MORE
    }
    frames.push({
      version: V2_VERSION,
      channel: params.channel,
      flags: frameFlags,
      msgType: params.msgType,
      streamId: params.streamId,
      seq: getSeq(),
      payload: payload.subarray(offset, end),
    })
    offset = end
  }
  return frames
}

export class V2FrameParser {
  private chunks: Uint8Array[] = []
  private headOffset = 0
  private bufferedBytes = 0

  get pendingBytes(): number {
    return this.bufferedBytes
  }

  reset(): void {
    this.chunks = []
    this.headOffset = 0
    this.bufferedBytes = 0
  }

  push(chunk: Uint8Array): V2Frame[] {
    if (chunk.byteLength === 0) return []
    this.chunks.push(chunk)
    this.bufferedBytes += chunk.byteLength

    const frames: V2Frame[] = []
    while (this.bufferedBytes >= V2_HEADER_BYTES) {
      const headerBuf = this.peekExact(V2_HEADER_BYTES)
      const header = decodeHeader(headerBuf, 0)
      const totalFrameBytes = V2_HEADER_BYTES + header.payloadLength
      if (this.bufferedBytes < totalFrameBytes) {
        break
      }
      this.consume(V2_HEADER_BYTES)
      const payload = header.payloadLength > 0 ? this.readExact(header.payloadLength) : new Uint8Array(0)
      frames.push({
        version: header.version,
        channel: header.channel,
        flags: header.flags,
        msgType: header.msgType,
        streamId: header.streamId,
        seq: header.seq,
        payload,
      })
    }
    return frames
  }

  private peekExact(length: number): Uint8Array {
    const first = this.chunks[0]!
    const availableInFirst = first.byteLength - this.headOffset
    if (availableInFirst >= length) {
      return first.subarray(this.headOffset, this.headOffset + length)
    }
    const out = Buffer.allocUnsafe(length)
    let copied = 0
    let idx = 0
    let offset = this.headOffset
    while (copied < length) {
      const c = this.chunks[idx]!
      const take = Math.min(c.byteLength - offset, length - copied)
      out.set(c.subarray(offset, offset + take), copied)
      copied += take
      idx += 1
      offset = 0
    }
    return out
  }

  private consume(length: number): void {
    let remaining = length
    this.bufferedBytes -= length
    while (remaining > 0) {
      const first = this.chunks[0]!
      const available = first.byteLength - this.headOffset
      if (remaining < available) {
        this.headOffset += remaining
        return
      }
      remaining -= available
      this.chunks.shift()
      this.headOffset = 0
    }
  }

  private readExact(length: number): Uint8Array {
    const first = this.chunks[0]!
    const availableInFirst = first.byteLength - this.headOffset
    if (availableInFirst >= length) {
      const out = Buffer.allocUnsafe(length)
      out.set(first.subarray(this.headOffset, this.headOffset + length), 0)
      this.consume(length)
      return out
    }
    const out = Buffer.allocUnsafe(length)
    let copied = 0
    while (copied < length) {
      const c = this.chunks[0]!
      const available = c.byteLength - this.headOffset
      const take = Math.min(available, length - copied)
      out.set(c.subarray(this.headOffset, this.headOffset + take), copied)
      copied += take
      this.consume(take)
    }
    return out
  }
}

export class V2MessageReassembler {
  private readonly pending = new Map<string, { chunks: Uint8Array[]; totalBytes: number; firstFrame: V2Frame }>()
  private readonly maxMessageBytes: number

  constructor(maxMessageBytes = V2_MAX_REASSEMBLED_MESSAGE_BYTES) {
    this.maxMessageBytes = maxMessageBytes
  }

  push(frame: V2Frame): V2Frame | null {
    const key = `${frame.streamId}:${frame.msgType}`
    const hasMore = (frame.flags & V2Flags.MORE) !== 0
    const existing = this.pending.get(key)

    if (!existing && !hasMore) {
      return frame
    }

    if (!existing) {
      if (frame.payload.byteLength > this.maxMessageBytes) {
        throw new V2ProtocolError('MESSAGE_TOO_LARGE', `Reassembled message exceeds ${this.maxMessageBytes} bytes`)
      }
      this.pending.set(key, {
        chunks: [frame.payload],
        totalBytes: frame.payload.byteLength,
        firstFrame: frame,
      })
      return null
    }

    existing.totalBytes += frame.payload.byteLength
    if (existing.totalBytes > this.maxMessageBytes) {
      this.pending.delete(key)
      throw new V2ProtocolError('MESSAGE_TOO_LARGE', `Reassembled message exceeds ${this.maxMessageBytes} bytes`)
    }
    existing.chunks.push(frame.payload)

    if (hasMore) {
      return null
    }

    this.pending.delete(key)
    const combined = Buffer.allocUnsafe(existing.totalBytes)
    let offset = 0
    for (const part of existing.chunks) {
      combined.set(part, offset)
      offset += part.byteLength
    }
    return {
      version: frame.version,
      channel: frame.channel,
      flags: (existing.firstFrame.flags & V2Flags.SYN) | (frame.flags & ~V2Flags.MORE),
      msgType: frame.msgType,
      streamId: frame.streamId,
      seq: frame.seq,
      payload: combined,
    }
  }

  clearStream(streamId: number): void {
    const prefix = `${streamId}:`
    for (const key of [...this.pending.keys()]) {
      if (key.startsWith(prefix)) {
        this.pending.delete(key)
      }
    }
  }

  clear(): void {
    this.pending.clear()
  }
}
