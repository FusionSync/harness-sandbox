/**
 * Standard HTTP JSON ControlPlaneAdapter (`createHttpControlPlaneAdapter`) supporting
 * native `harness-control` `/v1/mesh` and byte-compatible legacy `/client` prefixes,
 * plus v2 REST `/v1/nodes/:id` for node detail & metadata updates.
 */

import type {
  ControlPlaneAdapter,
  ControlPlanePathPrefix,
  DeviceEntry,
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

  const request = async <TRes>(method: string, fullPath: string, payload?: unknown): Promise<TRes> => {
    const baseUrl = normalizeBaseUrl(account.controlPlaneUrl())
    const url = `${baseUrl}${fullPath}`
    const token = await account.getAccessToken()
    const terminalId = opts.getTerminalId?.()

    const headers: Record<string, string> = {
      accept: 'application/json',
      ...(payload !== undefined ? { 'content-type': 'application/json' } : {}),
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
      method,
      headers,
      ...(payload !== undefined ? { body: JSON.stringify(payload) } : {}),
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
        || `ControlPlane HTTP ${res.status} on ${fullPath}`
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

  const post = <TRes>(subpath: string, payload: unknown): Promise<TRes> =>
    request<TRes>('POST', `${prefix}${subpath}`, payload ?? {})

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
    terminalDetail: async (req) => {
      const id = encodeURIComponent(req.node_id || req.terminal_id)
      const n = await request<Record<string, unknown>>('GET', `/v1/nodes/${id}`)
      const extra = (n.extra && typeof n.extra === 'object' ? n.extra : {}) as Record<string, unknown>
      return {
        node_id: typeof n.id === 'string' ? n.id : req.node_id,
        terminal_id: typeof extra.terminal_id === 'string' ? extra.terminal_id : req.terminal_id,
        device_net_id: typeof n.deviceNetId === 'string' ? n.deviceNetId : '',
        kind: typeof extra.kind === 'string' ? extra.kind : 'desktop',
        display_name: typeof n.displayName === 'string' ? n.displayName : undefined,
        hostname: typeof extra.hostname === 'string' ? extra.hostname : undefined,
        online: n.presence === 'online',
        presence: (typeof n.presence === 'string' ? n.presence : 'offline') as DeviceEntry['presence'],
        allow_remote_access: extra.allow_remote_access !== false,
        endpoints: Array.isArray(n.endpoints) ? (n.endpoints as string[]) : undefined,
      }
    },
    updateTerminalRemoteAccess: async (req) => {
      const id = encodeURIComponent(req.node_id || req.terminal_id)
      await request('PATCH', `/v1/nodes/${id}`, {
        extra: { allow_remote_access: req.allow_remote_access },
      })
    },
    updateTerminalDisplayName: async (req) => {
      const id = encodeURIComponent(req.node_id || req.terminal_id)
      await request('PATCH', `/v1/nodes/${id}`, {
        displayName: req.display_name,
      })
    },
  }
}
