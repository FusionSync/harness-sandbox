/**
 * Step-1 constant-time authentication gate for `/internal/control/*`.
 * Desktop default zero-exposure: if no internal token is configured, returns 403 immediately
 * without consuming any request body bytes.
 */

import { timingSafeEqual } from 'node:crypto'
import type { IncomingMessage, ServerResponse } from 'node:http'
import { resolveInternalToken, type MeshLogger } from '../../../harness-shared/src/index'

export interface HeadlessControlConfig {
  readonly internalToken?: string
  readonly mode?: 'cloud_host' | 'autonomous_agent' | 'standalone_pair' | string
  readonly persistFilePath?: string
  readonly cloudDriveDir?: string
  readonly logger?: MeshLogger
  readonly getLiveStreams?: () => number
}

export type AuthCheckResult =
  | { readonly ok: true }
  | { readonly ok: false; readonly status: 401 | 403; readonly error: string; readonly message: string }

export function readHeader(
  headers: IncomingMessage['headers'] | Record<string, string | string[] | undefined>,
  name: string,
): string | undefined {
  const lower = name.toLowerCase()
  for (const [k, v] of Object.entries(headers)) {
    if (k.toLowerCase() !== lower) continue
    if (typeof v === 'string') return v
    if (Array.isArray(v) && v.length > 0) return v[0]
  }
  return undefined
}

export function timingSafeTokenEqual(received: string | undefined, expected: string | undefined): boolean {
  if (typeof received !== 'string' || typeof expected !== 'string') return false
  if (received.length === 0 || expected.length === 0) return false
  const receivedBuf = Buffer.from(received, 'utf8')
  const expectedBuf = Buffer.from(expected, 'utf8')
  if (receivedBuf.length !== expectedBuf.length) return false
  return timingSafeEqual(receivedBuf, expectedBuf)
}

export function extractPresentedInternalTokens(req: Pick<IncomingMessage, 'headers'>): string[] {
  const out: string[] = []
  for (const name of ['x-harness-internal-token', 'x-dsh-internal-plugin-token', 'x-dsh-proxy-token']) {
    const value = readHeader(req.headers, name)?.trim()
    if (value) out.push(value)
  }
  const auth = readHeader(req.headers, 'authorization')?.trim()
  if (auth) {
    const match = /^Bearer\s+(.+)$/i.exec(auth)
    if (match?.[1]?.trim()) out.push(match[1].trim())
  }
  return out
}

export function hasValidInternalToken(req: Pick<IncomingMessage, 'headers'>, expected: string | undefined): boolean {
  if (!expected) return false
  let ok = false
  for (const candidate of extractPresentedInternalTokens(req)) {
    // Evaluate every candidate without early exit to avoid timing leakage.
    if (timingSafeTokenEqual(candidate, expected)) ok = true
  }
  return ok
}

export function authorizeControlRequest(
  req: Pick<IncomingMessage, 'headers'>,
  config: HeadlessControlConfig,
): AuthCheckResult {
  const expected = resolveInternalToken(config.internalToken)
  if (!expected) {
    return {
      ok: false,
      status: 403,
      error: 'headless_control_disabled',
      message: 'headless control is disabled (no internal control token configured)',
    }
  }
  if (!hasValidInternalToken(req, expected)) {
    return {
      ok: false,
      status: 401,
      error: 'unauthorized',
      message: 'invalid or missing internal control token',
    }
  }
  return { ok: true }
}

export function sendJson(res: ServerResponse, status: number, payload: unknown): void {
  const body = Buffer.from(JSON.stringify(payload), 'utf8')
  if (!res.headersSent && !res.destroyed) {
    res.writeHead(status, {
      'content-type': 'application/json; charset=utf-8',
      'content-length': String(body.byteLength),
      'cache-control': 'no-store',
    })
  }
  if (!res.destroyed && !res.writableEnded) {
    res.end(body)
  }
}

export function sendJsonAndClose(res: ServerResponse, status: number, payload: unknown): void {
  const body = Buffer.from(JSON.stringify(payload), 'utf8')
  if (!res.headersSent && !res.destroyed) {
    res.shouldKeepAlive = false
    res.writeHead(status, {
      'content-type': 'application/json; charset=utf-8',
      'content-length': String(body.byteLength),
      'cache-control': 'no-store',
      connection: 'close',
    })
  }
  if (!res.destroyed && !res.writableEnded) {
    res.end(body, () => {
      const socket = res.socket
      if (socket && !socket.destroyed) socket.destroySoon?.()
    })
  }
}
