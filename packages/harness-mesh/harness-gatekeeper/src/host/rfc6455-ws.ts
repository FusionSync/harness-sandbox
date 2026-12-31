/**
 * Zero-dependency RFC 6455 WebSocket client & server upgrade implementation for Node.js >= 22.
 * Supports text/binary frames, fragmented messages, ping/pong, close codes, masking,
 * custom upgrade headers (`Host`/`Origin`/`Cookie`), and both TCP and Unix Domain Sockets.
 */

import { createHash, randomBytes } from 'node:crypto'
import { EventEmitter } from 'node:events'
import http from 'node:http'
import https from 'node:https'
import type { Duplex } from 'node:stream'

const WS_GUID = '258EAFA5-E914-47DA-95CA-C5AB0DC85B11'
const MAX_WS_MESSAGE_BYTES = 64 * 1024 * 1024

export const WS_OPEN = 1
export const WS_CLOSING = 2
export const WS_CLOSED = 3

const OP_CONT = 0x0
const OP_TEXT = 0x1
const OP_BINARY = 0x2
const OP_CLOSE = 0x8
const OP_PING = 0x9
const OP_PONG = 0xa

function buildWsFrame(opcode: number, payload: Buffer, mask: boolean): Buffer {
  const len = payload.byteLength
  let hdrLen = 2
  if (len >= 126 && len <= 0xffff) hdrLen += 2
  else if (len > 0xffff) hdrLen += 8
  const maskBytes = mask ? 4 : 0
  const out = Buffer.allocUnsafe(hdrLen + maskBytes + len)

  out[0] = 0x80 | (opcode & 0x0f)
  let offset = 2
  if (len < 126) {
    out[1] = (mask ? 0x80 : 0) | len
  } else if (len <= 0xffff) {
    out[1] = (mask ? 0x80 : 0) | 126
    out.writeUInt16BE(len, 2)
    offset = 4
  } else {
    out[1] = (mask ? 0x80 : 0) | 127
    out.writeBigUInt64BE(BigInt(len), 2)
    offset = 10
  }

  if (mask) {
    const key = randomBytes(4)
    key.copy(out, offset)
    offset += 4
    for (let i = 0; i < len; i++) {
      out[offset + i] = payload[i]! ^ key[i & 3]!
    }
  } else if (len > 0) {
    payload.copy(out, offset)
  }
  return out
}

export class RawWebSocket extends EventEmitter {
  readonly protocol: string
  private readonly socket: Duplex
  private readonly isClient: boolean
  private _readyState: number = WS_OPEN
  private buffer: Buffer = Buffer.alloc(0)
  private fragOpcode: number | null = null
  private fragChunks: Buffer[] = []
  private fragBytes = 0
  private closeSent = false

  constructor(socket: Duplex, options: { isClient: boolean; protocol?: string; initialHead?: Buffer }) {
    super()
    this.socket = socket
    this.isClient = options.isClient
    this.protocol = options.protocol ?? ''

    socket.on('data', (chunk: Buffer | string) => {
      const buf = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk)
      this.onData(buf)
    })
    socket.on('close', () => {
      if (this._readyState !== WS_CLOSED) {
        this._readyState = WS_CLOSED
        this.emit('close', 1006, Buffer.alloc(0))
      }
    })
    socket.on('error', (err) => {
      this.emit('error', err)
    })

    if (options.initialHead && options.initialHead.byteLength > 0) {
      queueMicrotask(() => this.onData(options.initialHead!))
    }
  }

  get readyState(): number {
    return this._readyState
  }

  get bufferedAmount(): number {
    return this.socket.writableLength ?? 0
  }

  pause(): void {
    this.socket.pause()
  }

  resume(): void {
    this.socket.resume()
  }

  send(data: string | Buffer | Uint8Array, options?: { binary?: boolean }): void {
    if (this._readyState !== WS_OPEN) return
    const isBinary = options?.binary ?? typeof data !== 'string'
    const payload = typeof data === 'string'
      ? Buffer.from(data, 'utf8')
      : (Buffer.isBuffer(data) ? data : Buffer.from(data.buffer, data.byteOffset, data.byteLength))
    this.socket.write(buildWsFrame(isBinary ? OP_BINARY : OP_TEXT, payload, this.isClient))
  }

  ping(data?: Buffer | Uint8Array): void {
    if (this._readyState !== WS_OPEN) return
    const payload = data ? Buffer.from(data) : Buffer.alloc(0)
    this.socket.write(buildWsFrame(OP_PING, payload, this.isClient))
  }

  pong(data?: Buffer | Uint8Array): void {
    if (this._readyState !== WS_OPEN) return
    const payload = data ? Buffer.from(data) : Buffer.alloc(0)
    this.socket.write(buildWsFrame(OP_PONG, payload, this.isClient))
  }

  close(code = 1000, reason = ''): void {
    if (this._readyState === WS_CLOSED || this.closeSent) return
    this.closeSent = true
    this._readyState = WS_CLOSING
    const safeCode = code >= 1000 && code <= 4999 && code !== 1005 && code !== 1006 && code !== 1015 ? code : 1000
    const reasonBuf = Buffer.from(reason.slice(0, 120), 'utf8')
    const body = Buffer.allocUnsafe(2 + reasonBuf.byteLength)
    body.writeUInt16BE(safeCode, 0)
    reasonBuf.copy(body, 2)
    try {
      this.socket.write(buildWsFrame(OP_CLOSE, body, this.isClient))
      this.socket.end()
    } catch {
      this.socket.destroy()
    }
  }

  terminate(): void {
    this._readyState = WS_CLOSED
    this.socket.destroy()
  }

  private onData(chunk: Buffer): void {
    if (this._readyState === WS_CLOSED) return
    this.buffer = this.buffer.byteLength === 0 ? chunk : Buffer.concat([this.buffer, chunk])

    while (this.buffer.byteLength >= 2) {
      const b0 = this.buffer[0]!
      const b1 = this.buffer[1]!
      const fin = (b0 & 0x80) !== 0
      const opcode = b0 & 0x0f
      const masked = (b1 & 0x80) !== 0
      let payloadLen = b1 & 0x7f
      let offset = 2

      if (payloadLen === 126) {
        if (this.buffer.byteLength < 4) return
        payloadLen = this.buffer.readUInt16BE(2)
        offset = 4
      } else if (payloadLen === 127) {
        if (this.buffer.byteLength < 10) return
        const bigLen = this.buffer.readBigUInt64BE(2)
        if (bigLen > BigInt(MAX_WS_MESSAGE_BYTES)) {
          this.close(1009, 'Frame too large')
          return
        }
        payloadLen = Number(bigLen)
        offset = 10
      }

      if (payloadLen > MAX_WS_MESSAGE_BYTES) {
        this.close(1009, 'Frame too large')
        return
      }

      const maskLen = masked ? 4 : 0
      if (this.buffer.byteLength < offset + maskLen + payloadLen) return

      let payload: Buffer
      if (masked) {
        const maskKey = this.buffer.subarray(offset, offset + 4)
        offset += 4
        payload = Buffer.allocUnsafe(payloadLen)
        for (let i = 0; i < payloadLen; i++) {
          payload[i] = this.buffer[offset + i]! ^ maskKey[i & 3]!
        }
      } else {
        payload = Buffer.from(this.buffer.subarray(offset, offset + payloadLen))
      }
      this.buffer = this.buffer.subarray(offset + payloadLen)

      this.handleFrame(fin, opcode, payload)
      if (this._readyState === WS_CLOSED) return
    }
  }

  private handleFrame(fin: boolean, opcode: number, payload: Buffer): void {
    if (opcode === OP_PING) {
      this.emit('ping', payload)
      if (this._readyState === WS_OPEN) {
        this.pong(payload)
      }
      return
    }
    if (opcode === OP_PONG) {
      this.emit('pong', payload)
      return
    }
    if (opcode === OP_CLOSE) {
      let code = 1000
      let reasonBuf: Buffer = Buffer.alloc(0)
      if (payload.byteLength >= 2) {
        code = payload.readUInt16BE(0)
        reasonBuf = payload.subarray(2)
      }
      if (!this.closeSent && this._readyState === WS_OPEN) {
        this.close(code, reasonBuf.toString('utf8'))
      }
      this._readyState = WS_CLOSED
      this.emit('close', code, reasonBuf)
      this.socket.destroy()
      return
    }

    if (opcode === OP_TEXT || opcode === OP_BINARY) {
      if (fin) {
        this.emit('message', payload, opcode === OP_BINARY)
      } else {
        this.fragOpcode = opcode
        this.fragChunks = [payload]
        this.fragBytes = payload.byteLength
      }
      return
    }

    if (opcode === OP_CONT && this.fragOpcode !== null) {
      this.fragBytes += payload.byteLength
      if (this.fragBytes > MAX_WS_MESSAGE_BYTES) {
        this.fragOpcode = null
        this.fragChunks = []
        this.fragBytes = 0
        this.close(1009, 'Message too large')
        return
      }
      this.fragChunks.push(payload)
      if (fin) {
        const combined = Buffer.concat(this.fragChunks, this.fragBytes)
        const isBinary = this.fragOpcode === OP_BINARY
        this.fragOpcode = null
        this.fragChunks = []
        this.fragBytes = 0
        this.emit('message', combined, isBinary)
      }
    }
  }
}

export function acceptWebSocketUpgrade(
  req: http.IncomingMessage,
  socket: Duplex,
  head: Buffer,
  options?: { protocol?: string },
): RawWebSocket | null {
  const wsKey = req.headers['sec-websocket-key']
  const keyStr = Array.isArray(wsKey) ? wsKey[0] : wsKey
  if (!keyStr || !keyStr.trim()) {
    socket.write('HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n')
    socket.destroy()
    return null
  }
  const accept = createHash('sha1').update(`${keyStr.trim()}${WS_GUID}`).digest('base64')
  const lines = [
    'HTTP/1.1 101 Switching Protocols',
    'Upgrade: websocket',
    'Connection: Upgrade',
    `Sec-WebSocket-Accept: ${accept}`,
  ]
  if (options?.protocol) {
    lines.push(`Sec-WebSocket-Protocol: ${options.protocol}`)
  }
  socket.write(`${lines.join('\r\n')}\r\n\r\n`)
  return new RawWebSocket(socket, {
    isClient: false,
    protocol: options?.protocol,
    initialHead: head,
  })
}

export interface ConnectRawWebSocketOptions {
  readonly url: string
  readonly headers?: Record<string, string>
  readonly protocols?: readonly string[]
  readonly socketPath?: string
  readonly timeoutMs?: number
}

export function connectRawWebSocket(options: ConnectRawWebSocketOptions): Promise<RawWebSocket> {
  return new Promise<RawWebSocket>((resolve, reject) => {
    const parsed = new URL(options.url)
    const isSecure = parsed.protocol === 'wss:' || parsed.protocol === 'https:'
    const mod = isSecure ? https : http
    const key = randomBytes(16).toString('base64')
    const expectedAccept = createHash('sha1').update(`${key}${WS_GUID}`).digest('base64')

    const reqHeaders: Record<string, string> = {
      ...(options.headers ?? {}),
      upgrade: 'websocket',
      connection: 'Upgrade',
      'sec-websocket-key': key,
      'sec-websocket-version': '13',
    }
    if (options.protocols && options.protocols.length > 0) {
      reqHeaders['sec-websocket-protocol'] = options.protocols.join(', ')
    }

    const req = mod.request({
      ...(options.socketPath
        ? { socketPath: options.socketPath }
        : {
            hostname: parsed.hostname,
            port: parsed.port ? Number(parsed.port) : (isSecure ? 443 : 80),
          }),
      path: `${parsed.pathname}${parsed.search}`,
      method: 'GET',
      headers: reqHeaders,
      timeout: options.timeoutMs ?? 10_000,
    })

    let settled = false
    const fail = (err: Error) => {
      if (settled) return
      settled = true
      reject(err)
    }

    req.once('upgrade', (res, socket, head) => {
      if (settled) {
        socket.destroy()
        return
      }
      const acceptHeader = res.headers['sec-websocket-accept']
      const accept = Array.isArray(acceptHeader) ? acceptHeader[0] : acceptHeader
      if (accept !== expectedAccept) {
        socket.destroy()
        fail(Object.assign(new Error('Invalid Sec-WebSocket-Accept header'), { status: 502 }))
        return
      }
      settled = true
      const protoHdr = res.headers['sec-websocket-protocol']
      const protocol = Array.isArray(protoHdr) ? protoHdr[0] : protoHdr
      resolve(new RawWebSocket(socket, { isClient: true, protocol, initialHead: head }))
    })

    req.once('response', (res) => {
      const status = res.statusCode ?? 502
      res.resume()
      fail(Object.assign(new Error(`Upstream WebSocket rejected with status ${status}`), { status }))
    })

    req.once('timeout', () => {
      req.destroy(new Error('WebSocket upgrade timed out'))
    })

    req.once('error', (err) => {
      fail(Object.assign(err, { status: 502 }))
    })

    req.end()
  })
}
