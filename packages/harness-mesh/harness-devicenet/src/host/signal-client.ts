/**
 * Embedded WebSocket signaling client for `harness-control` `/v1/signal/ws`.
 * Uses Node.js >= 22 built-in WebSocket (zero external runtime dependencies).
 */

import { NOOP_LOGGER, type MeshLogger } from '../../../harness-shared/src/index'
import type { MeshSignalEnvelope } from './types'

export interface SignalWsClientOptions {
  readonly websocketUrl: string
  readonly token: string
  readonly onSignal: (envelope: MeshSignalEnvelope) => void
  readonly onConnected?: () => void
  readonly onDisconnected?: (reason: string) => void
  readonly refreshToken?: () => Promise<{ websocketUrl: string; token: string }>
  readonly logger?: MeshLogger
}

function attachTokenToUrl(wsUrl: string, token: string): string {
  try {
    const u = new URL(wsUrl)
    u.searchParams.set('token', token)
    return u.toString()
  } catch {
    const sep = wsUrl.includes('?') ? '&' : '?'
    return `${wsUrl}${sep}token=${encodeURIComponent(token)}`
  }
}

function normalizeSignalEnvelope(raw: Record<string, unknown>): MeshSignalEnvelope | null {
  const kind = typeof raw.kind === 'string'
    ? raw.kind
    : (typeof raw.Kind === 'string' ? raw.Kind : '')
  if (!kind) return null

  const normalizeNodeRef = (val: unknown) => {
    if (typeof val === 'string') return val
    if (!val || typeof val !== 'object') return undefined
    const rec = val as Record<string, unknown>
    const owner = rec.Owner && typeof rec.Owner === 'object' ? (rec.Owner as Record<string, unknown>) : undefined
    return {
      tenantId: String(rec.tenantId ?? rec.TenantID ?? owner?.TenantID ?? owner?.tenantId ?? ''),
      userId: String(rec.userId ?? rec.UserID ?? owner?.UserID ?? owner?.userId ?? ''),
      nodeId: String(rec.nodeId ?? rec.NodeID ?? ''),
    }
  }

  return {
    from: normalizeNodeRef(raw.from ?? raw.From),
    to: normalizeNodeRef(raw.to ?? raw.To),
    ...(typeof raw.from_terminal_id === 'string' ? { from_terminal_id: raw.from_terminal_id } : {}),
    ...(typeof raw.to_terminal_id === 'string' ? { to_terminal_id: raw.to_terminal_id } : {}),
    ...(typeof (raw.targetBootId ?? raw.TargetBootID) === 'string'
      ? { targetBootId: String(raw.targetBootId ?? raw.TargetBootID) }
      : {}),
    kind,
    payload: raw.payload !== undefined ? raw.payload : raw.Payload,
    ...(typeof (raw.sentAt ?? raw.CreatedAt) === 'string'
      ? { sentAt: String(raw.sentAt ?? raw.CreatedAt) }
      : {}),
  }
}

export class MeshSignalWsClient {
  private websocketUrl: string
  private token: string
  private readonly onSignal: (envelope: MeshSignalEnvelope) => void
  private readonly onConnected?: () => void
  private readonly onDisconnected?: (reason: string) => void
  private readonly refreshToken?: () => Promise<{ websocketUrl: string; token: string }>
  private readonly logger: MeshLogger

  private ws: WebSocket | null = null
  private connected = false
  private closed = false
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null
  private reconnectAttempt = 0

  constructor(options: SignalWsClientOptions) {
    this.websocketUrl = options.websocketUrl
    this.token = options.token
    this.onSignal = options.onSignal
    this.onConnected = options.onConnected
    this.onDisconnected = options.onDisconnected
    this.refreshToken = options.refreshToken
    this.logger = options.logger ?? NOOP_LOGGER
  }

  get isConnected(): boolean {
    return this.connected
  }

  connect(timeoutMs = 10_000): Promise<void> {
    if (this.closed) return Promise.reject(new Error('MeshSignalWsClient is closed'))
    if (this.connected && this.ws) return Promise.resolve()

    return new Promise<void>((resolve, reject) => {
      const targetUrl = attachTokenToUrl(this.websocketUrl, this.token)
      const ws = new WebSocket(targetUrl)
      this.ws = ws
      let settled = false

      const timer = setTimeout(() => {
        if (settled) return
        settled = true
        try {
          ws.close()
        } catch {
          // ignore
        }
        reject(new Error(`Signaling WebSocket connection timed out after ${timeoutMs}ms`))
      }, timeoutMs)
      timer.unref?.()

      ws.addEventListener('open', () => {
        clearTimeout(timer)
        this.connected = true
        this.reconnectAttempt = 0
        this.onConnected?.()
        if (!settled) {
          settled = true
          resolve()
        }
      })

      ws.addEventListener('message', (event) => {
        try {
          const text = typeof event.data === 'string'
            ? event.data
            : Buffer.from(event.data as ArrayBuffer).toString('utf8')
          const parsed = JSON.parse(text) as Record<string, unknown>
          if (parsed && typeof parsed === 'object') {
            const normalized = normalizeSignalEnvelope(parsed)
            if (normalized) {
              this.onSignal(normalized)
            }
          }
        } catch (err) {
          this.logger.warn('harness-devicenet: failed to parse signaling frame', {
            error: err instanceof Error ? err.message : String(err),
          })
        }
      })

      ws.addEventListener('close', (event) => {
        clearTimeout(timer)
        const wasConnected = this.connected
        this.connected = false
        if (this.ws === ws) this.ws = null
        const reason = event.reason || `code_${event.code}`
        if (wasConnected) {
          this.onDisconnected?.(reason)
        }
        if (!settled) {
          settled = true
          reject(new Error(`Signaling WebSocket closed before open (${reason})`))
        } else if (!this.closed) {
          this.scheduleReconnect()
        }
      })

      ws.addEventListener('error', () => {
        clearTimeout(timer)
        if (!settled) {
          settled = true
          reject(new Error('Signaling WebSocket connection error'))
        }
      })
    })
  }

  close(): void {
    this.closed = true
    this.connected = false
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer)
      this.reconnectTimer = null
    }
    const ws = this.ws
    this.ws = null
    if (ws) {
      try {
        ws.close(1000, 'client_shutdown')
      } catch {
        // ignore
      }
    }
  }

  private scheduleReconnect(): void {
    if (this.closed || this.reconnectTimer) return
    const delayMs = Math.min(30_000, 500 * Math.pow(2, Math.min(this.reconnectAttempt, 6)))
    this.reconnectAttempt += 1
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null
      if (this.closed) return
      void (async () => {
        try {
          if (this.refreshToken) {
            const refreshed = await this.refreshToken()
            this.websocketUrl = refreshed.websocketUrl
            this.token = refreshed.token
          }
          await this.connect()
        } catch {
          if (!this.closed) this.scheduleReconnect()
        }
      })()
    }, delayMs)
    this.reconnectTimer.unref?.()
  }
}
