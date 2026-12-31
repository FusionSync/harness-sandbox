/**
 * Standard HTTP JSON ControlPlaneAdapter (`createHttpControlPlaneAdapter`) supporting
 * native `harness-control` `/v1/mesh` and byte-compatible legacy `/client` prefixes.
 */

import type {
  ControlPlaneAdapter,
  ControlPlanePathPrefix,
  MeshAccountProvider,
} from './contracts'

const DEFAULT_HTTP_TIMEOUT_MS = 30_000

export interface HttpControlPlaneAdapterOptions {
  readonly pathPrefix?: ControlPlanePathPrefix
  readonly timeoutMs?: number
  readonly headers?: Record<string, string>
  readonly getTerminalId?: () => string | undefined
  readonly fetchImpl?: typeof globalThis.fetch
}

function normalizeBaseUrl(raw: string): string {
  const trimmed = raw.trim().replace(/\/+$/, '')
  if (!trimmed) {
    throw new Error('ControlPlaneAdapter: controlPlaneUrl must be a non-empty URL')
  }
  return trimmed
}

function normalizePathPrefix(prefix?: ControlPlanePathPrefix): string {
  const raw = (prefix ?? '/v1/mesh').trim()
  if (!raw || raw === '/') return ''
  const withLeading = raw.startsWith('/') ? raw : `/${raw}`
  return withLeading.replace(/\/+$/, '')
}

export function createHttpControlPlaneAdapter(
  account: MeshAccountProvider,
  opts: HttpControlPlaneAdapterOptions = {},
): ControlPlaneAdapter {
  const fetchFn = opts.fetchImpl ?? globalThis.fetch
  const prefix = normalizePathPrefix(opts.pathPrefix)
  const timeoutMs = opts.timeoutMs ?? DEFAULT_HTTP_TIMEOUT_MS

  const post = async <TRes>(subpath: string, payload: unknown): Promise<TRes> => {
    const baseUrl = normalizeBaseUrl(account.controlPlaneUrl())
    const url = `${baseUrl}${prefix}${subpath}`
    const token = await account.getAccessToken()
    const terminalId = opts.getTerminalId?.()

    const headers: Record<string, string> = {
      accept: 'application/json',
      'content-type': 'application/json',
      ...(opts.headers ?? {}),
    }
    if (token && token.trim()) {
      const clean = token.trim()
      if (!headers.authorization && !headers.Authorization) {
        headers.authorization = `Bearer ${clean}`
      }
      if (!headers['access-token']) {
        headers['access-token'] = clean
      }
    }
    if (terminalId && terminalId.trim() && !headers['x-terminal-id']) {
      headers['x-terminal-id'] = terminalId.trim()
    }

    const res = await fetchFn(url, {
      method: 'POST',
      headers,
      body: JSON.stringify(payload ?? {}),
      signal: AbortSignal.timeout(timeoutMs),
    })

    const text = await res.text()
    let parsed: unknown = undefined
    if (text.trim().length > 0) {
      try {
        parsed = JSON.parse(text)
      } catch {
        parsed = undefined
      }
    }

    if (!res.ok) {
      const rec = parsed && typeof parsed === 'object' ? (parsed as Record<string, unknown>) : undefined
      const errObj = rec?.error && typeof rec.error === 'object' ? (rec.error as Record<string, unknown>) : undefined
      const code = rec?.code ?? errObj?.code
      const msg =
        (typeof rec?.msg === 'string' && rec.msg)
        || (typeof rec?.message === 'string' && rec.message)
        || (typeof errObj?.message === 'string' && errObj.message)
        || `ControlPlane HTTP ${res.status} on ${subpath}`
      throw Object.assign(new Error(msg), {
        status: res.status,
        httpStatus: res.status,
        ...(code !== undefined ? { code } : {}),
      })
    }

    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      const rec = parsed as Record<string, unknown>
      if ('data' in rec && rec.data !== undefined && ('code' in rec || 'msg' in rec || 'success' in rec)) {
        return rec.data as TRes
      }
    }
    return (parsed ?? ({} as unknown)) as TRes
  }

  return {
    challenge: (req) => post('/devicenet/challenge', req),
    register: (req) => post('/devicenet/register', req),
    updateEndpoints: (req) => post('/devicenet/endpoints', req).then(() => undefined),
    ready: (req) => post('/devicenet/ready', req).then(() => undefined),
    token: (req) => post('/devicenet/token', req),
    iceServers: (req) => post('/devicenet/ice_servers', req),
    devices: () => post('/devicenet/devices', {}),
    signal: (req) => post('/devicenet/signal', req),
    close: (req) => post('/devicenet/close', req).then(() => undefined),
    auditReport: (req) => post('/devicenet/audit/report', req).then(() => undefined),
    terminalDetail: (req) => post('/terminal/detail', req),
    updateTerminalRemoteAccess: (req) => post('/terminal/update', req).then(() => undefined),
    updateTerminalDisplayName: (req) => post('/terminal/update', req).then(() => undefined),
    reportRegister: (req) => post('/terminal/report/register', req),
    reportHeartbeat: (req) => post('/terminal/report/heartbeat', req),
    reportClose: (req) => post('/terminal/report/close', req).then(() => undefined),
  }
}
