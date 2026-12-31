import fs from 'node:fs'
import http from 'node:http'
import type { AddressInfo } from 'node:net'
import path from 'node:path'
import type { Duplex } from 'node:stream'
import type { GatekeeperCore } from './gatekeeper-core'
import { WS_OPEN, acceptWebSocketUpgrade, type RawWebSocket } from './rfc6455-ws'

const CLIENT_WS_HIGH_WATER_BYTES = 4 * 1024 * 1024
const CLIENT_WS_LOW_WATER_BYTES = 1024 * 1024

function waitForClientDrain(ws: RawWebSocket): Promise<void> | undefined {
  if (ws.bufferedAmount <= CLIENT_WS_HIGH_WATER_BYTES) return undefined
  return new Promise<void>((resolve) => {
    const timer = setInterval(() => {
      if (ws.readyState !== WS_OPEN || ws.bufferedAmount <= CLIENT_WS_LOW_WATER_BYTES) {
        clearInterval(timer)
        resolve()
      }
    }, 5)
    timer.unref?.()
  })
}

export interface DirectHttpAdapterOptions {
  readonly host?: string
  readonly port?: number
  readonly socketPath?: string
}

function unlinkSocketFileSafely(targetPath: string): void {
  try {
    const stat = fs.lstatSync(targetPath)
    if (stat.isDirectory()) {
      throw new Error(`Gatekeeper socketPath "${targetPath}" is a directory; refusing to unlink`)
    }
    fs.unlinkSync(targetPath)
  } catch (err) {
    if ((err as NodeJS.ErrnoException)?.code === 'ENOENT') {
      return
    }
    throw err
  }
}

export class DirectHttpAdapter {
  private readonly gatekeeper: GatekeeperCore
  private readonly host: string
  private readonly requestedPort: number
  private readonly requestedSocketPath: string | null
  private server: http.Server | null = null
  private readonly activeClients = new Set<RawWebSocket>()
  private boundPort: number | null = null
  private boundSocketPath: string | null = null

  constructor(gatekeeper: GatekeeperCore, options: DirectHttpAdapterOptions = {}) {
    this.gatekeeper = gatekeeper
    const rawSocket = typeof options.socketPath === 'string' ? options.socketPath.trim() : ''
    this.requestedSocketPath = rawSocket.length > 0 ? path.resolve(rawSocket) : null
    this.host = options.host ?? '127.0.0.1'
    this.requestedPort = options.port ?? 0
  }

  get isUnixSocket(): boolean {
    return this.requestedSocketPath !== null
  }

  get socketPath(): string | null {
    return this.boundSocketPath
  }

  get port(): number | null {
    return this.boundPort
  }

  get activeWebSocketCount(): number {
    return this.activeClients.size
  }

  get origin(): string | null {
    if (this.boundSocketPath !== null) {
      return `unix:${this.boundSocketPath}`
    }
    if (this.boundPort === null) return null
    const host = this.host.includes(':') ? `[${this.host}]` : this.host
    return `http://${host}:${this.boundPort}`
  }

  async start(): Promise<{ host: string; port: number; socketPath?: string; origin: string }> {
    if (this.server) {
      return {
        host: this.boundSocketPath ? 'unix' : this.host,
        port: this.boundPort ?? 0,
        ...(this.boundSocketPath ? { socketPath: this.boundSocketPath } : {}),
        origin: this.origin!,
      }
    }

    const server = http.createServer((req, res) => {
      void this.handleHttpRequest(req, res)
    })

    server.on('upgrade', (req, socket, head) => {
      void this.handleUpgrade(req, socket, head)
    })

    if (this.requestedSocketPath !== null) {
      const sockPath = this.requestedSocketPath
      fs.mkdirSync(path.dirname(sockPath), { recursive: true, mode: 0o700 })
      unlinkSocketFileSafely(sockPath)

      await new Promise<void>((resolve, reject) => {
        server.once('error', reject)
        server.listen(sockPath, () => {
          server.off('error', reject)
          try {
            if (process.platform !== 'win32') {
              fs.chmodSync(sockPath, 0o600)
            }
            this.boundSocketPath = sockPath
            this.boundPort = 0
            resolve()
          } catch (chmodErr) {
            server.close(() => {
              try {
                unlinkSocketFileSafely(sockPath)
              } catch {
                // ignore
              }
              reject(chmodErr)
            })
          }
        })
      })
    } else {
      await new Promise<void>((resolve, reject) => {
        server.once('error', reject)
        server.listen(this.requestedPort, this.host, () => {
          server.off('error', reject)
          const addr = server.address() as AddressInfo | null
          this.boundPort = addr?.port ?? this.requestedPort
          resolve()
        })
      })
    }

    this.server = server
    this.gatekeeper.logger.info('harness-gatekeeper: direct HTTP+WS adapter listening', {
      origin: this.origin,
      transport: this.isUnixSocket ? 'direct-uds' : 'direct-http',
    })
    return {
      host: this.boundSocketPath ? 'unix' : this.host,
      port: this.boundPort ?? 0,
      ...(this.boundSocketPath ? { socketPath: this.boundSocketPath } : {}),
      origin: this.origin!,
    }
  }

  async stop(): Promise<void> {
    const server = this.server
    const socketToCleanup = this.boundSocketPath
    this.server = null
    this.boundPort = null
    this.boundSocketPath = null

    for (const client of [...this.activeClients]) {
      client.terminate()
    }
    this.activeClients.clear()

    if (server) {
      server.closeAllConnections?.()
      await new Promise<void>((resolve) => server.close(() => resolve()))
    }
    if (socketToCleanup) {
      try {
        unlinkSocketFileSafely(socketToCleanup)
      } catch {
        // ignore
      }
    }
  }

  private async handleHttpRequest(req: http.IncomingMessage, res: http.ServerResponse): Promise<void> {
    const auth = this.gatekeeper.authenticateDirectRequest(req.headers, {
      isUnixSocket: this.isUnixSocket,
    })
    if (!auth.ok) {
      const body = JSON.stringify({
        ok: false,
        error: { code: auth.status === 401 ? 'gatekeeper/unauthorized' : 'gatekeeper/forbidden', message: auth.reason },
      })
      res.writeHead(auth.status, {
        'content-type': 'application/json; charset=utf-8',
        'content-length': String(Buffer.byteLength(body)),
        'cache-control': 'no-store',
      })
      res.end(body)
      return
    }

    const abort = new AbortController()
    res.on('close', () => {
      if (!res.writableEnded) abort.abort()
    })

    const method = req.method ?? 'GET'
    const hasRequestBody = method !== 'GET' && method !== 'HEAD' && method !== 'OPTIONS'

    await this.gatekeeper.handleHttp(
      {
        caller: auth.caller,
        method,
        path: req.url ?? '/',
        headers: req.headers,
        ...(hasRequestBody ? { bodyStream: req as AsyncIterable<Uint8Array> } : {}),
        signal: abort.signal,
      },
      {
        onHead: (head) => {
          if (res.headersSent || res.destroyed) return
          res.writeHead(head.status, head.statusText, head.headers)
        },
        onChunk: async (chunk) => {
          if (res.destroyed || res.writableEnded) return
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
        },
        onEnd: () => {
          if (!res.destroyed && !res.writableEnded) {
            res.end()
          }
        },
        onError: (err) => {
          if (!res.headersSent) {
            const body = JSON.stringify({
              ok: false,
              error: { code: 'gatekeeper/upstream-error', message: err.message },
            })
            res.writeHead(502, {
              'content-type': 'application/json; charset=utf-8',
              'content-length': String(Buffer.byteLength(body)),
            })
            res.end(body)
          } else {
            res.destroy(err)
          }
        },
      },
    )
  }

  private async handleUpgrade(
    req: http.IncomingMessage,
    socket: Duplex,
    head: Buffer,
  ): Promise<void> {
    const auth = this.gatekeeper.authenticateDirectRequest(req.headers, {
      isUnixSocket: this.isUnixSocket,
    })
    if (!auth.ok) {
      const statusText = auth.status === 401 ? 'Unauthorized' : 'Forbidden'
      socket.write(`HTTP/1.1 ${auth.status} ${statusText}\r\nConnection: close\r\n\r\n`)
      socket.destroy()
      return
    }

    const reqPath = req.url ?? '/'
    const protocolsHeader = req.headers['sec-websocket-protocol']
    const protocols = typeof protocolsHeader === 'string'
      ? protocolsHeader.split(',').map((p) => p.trim()).filter(Boolean)
      : undefined

    let clientWs: RawWebSocket | null = null
    let negotiatedProtocol: string | undefined
    const pendingOutbound: Array<{ type: 'text'; data: string } | { type: 'binary'; data: Buffer }> = []

    const upstream = await this.gatekeeper.handleWebSocket(
      {
        caller: auth.caller,
        path: reqPath,
        protocols,
      },
      {
        onOpen: (protocol) => {
          negotiatedProtocol = protocol
        },
        onText: (text) => {
          if (clientWs && clientWs.readyState === WS_OPEN) {
            clientWs.send(text, { binary: false })
            return waitForClientDrain(clientWs)
          } else if (!clientWs) {
            pendingOutbound.push({ type: 'text', data: text })
          }
          return undefined
        },
        onBinary: (data) => {
          if (clientWs && clientWs.readyState === WS_OPEN) {
            clientWs.send(data, { binary: true })
            return waitForClientDrain(clientWs)
          } else if (!clientWs) {
            pendingOutbound.push({ type: 'binary', data })
          }
          return undefined
        },
        onPing: (data) => {
          if (clientWs && clientWs.readyState === WS_OPEN) clientWs.ping(data)
        },
        onPong: (data) => {
          if (clientWs && clientWs.readyState === WS_OPEN) clientWs.pong(data)
        },
        onClose: (code, reason) => {
          if (clientWs && clientWs.readyState === WS_OPEN) {
            clientWs.close(code, reason)
          }
        },
        onError: (status, message) => {
          const reason = status === 403 ? 'Forbidden' : (status === 401 ? 'Unauthorized' : 'Bad Gateway')
          if (!socket.destroyed) {
            socket.write(`HTTP/1.1 ${status} ${reason}\r\nContent-Type: text/plain\r\nConnection: close\r\n\r\n${message}`)
            socket.destroy()
          }
        },
      },
    )

    if (!upstream) return

    const ws = acceptWebSocketUpgrade(req, socket, head, { protocol: negotiatedProtocol })
    if (!ws) {
      upstream.close(1002, 'bad_upgrade')
      return
    }
    clientWs = ws
    this.activeClients.add(ws)
    for (const msg of pendingOutbound.splice(0)) {
      if (ws.readyState === WS_OPEN) {
        ws.send(msg.data, { binary: msg.type === 'binary' })
      }
    }
    ws.on('message', (data: Buffer, isBinary: boolean) => {
      if (isBinary) {
        upstream.sendBinary(data)
      } else {
        upstream.sendText(data.toString('utf8'))
      }
    })
    ws.on('ping', (data: Buffer) => upstream.ping(data))
    ws.on('pong', (data: Buffer) => upstream.pong(data))
    ws.on('close', (code: number, reasonBuf: Buffer) => {
      this.activeClients.delete(ws)
      upstream.close(code || 1000, reasonBuf ? reasonBuf.toString('utf8') : '')
    })
    ws.on('error', () => {
      this.activeClients.delete(ws)
      upstream.close(1011, 'client ws error')
    })
  }
}
