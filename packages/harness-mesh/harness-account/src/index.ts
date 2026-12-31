/**
 * HarnessAccountService — default open-source implementation of MeshAccountProvider.
 *
 * Supports three credential sources:
 *   1. Static configuration or environment variables (`HARNESS_CONTROL_PLANE_URL`, `HARNESS_ACCESS_TOKEN`)
 *   2. Headless injection via `harness/credentials-injected` event (driven by harness-headless-control)
 *   3. Device pairing flow (`POST /v1/pair/exchange` & `POST /v1/pair/start`) against harness-control builtin Auth
 */

import {
  MeshEvents,
  MeshServices,
  resolveContextLogger,
  type CredentialsInjected,
  type MeshAccountProvider,
  type MeshContextLike,
  type MeshPrincipal,
} from '../../harness-shared/src/index'
import { HarnessAccountRpc, type MeshAccountSnapshot } from './rpc'

export type AccountSourceKind = 'none' | 'static' | 'headless' | 'pairing'

export interface HarnessAccountConfig {
  readonly controlPlaneUrl?: string
  readonly accessToken?: string
  readonly principal?: MeshPrincipal
  readonly tenantId?: string
  readonly userId?: string
  readonly displayName?: string
  /** Optional pairing code for automated `--pair <code>` enrollment on startup. */
  readonly pairingCode?: string
  readonly nodeId?: string
  readonly fetchImpl?: typeof globalThis.fetch
  readonly env?: NodeJS.ProcessEnv
}

export interface PairingExchangeResponse {
  readonly token: string
  readonly tenantId: string
  readonly userId: string
  readonly subject?: string
  readonly expiresAt?: string
}

export interface PairingStartResponse {
  readonly code: string
  readonly expiresAt: string
}

function normalizeUrl(raw: string | undefined): string {
  return (raw ?? '').trim().replace(/\/+$/, '')
}

function parseExpiresAtMs(value: unknown): number | undefined {
  if (typeof value === 'number' && Number.isFinite(value)) {
    return value > 1e12 ? value : value * 1000
  }
  if (typeof value === 'string' && value.trim()) {
    const ms = Date.parse(value.trim())
    if (Number.isFinite(ms)) return ms
  }
  return undefined
}

export class HarnessAccountService implements MeshAccountProvider {
  readonly ready: Promise<void>
  private readonly ctx?: MeshContextLike
  private readonly fetchFn: typeof globalThis.fetch
  private readonly listeners = new Set<(principal: MeshPrincipal | null) => void>()

  private _controlPlaneUrl = ''
  private _accessToken: string | null = null
  private _principal: MeshPrincipal | null = null
  private _source: AccountSourceKind = 'none'
  private resolveReady!: () => void

  constructor(ctx?: MeshContextLike, config: HarnessAccountConfig = {}) {
    this.ctx = ctx
    this.fetchFn = config.fetchImpl ?? globalThis.fetch
    this.ready = new Promise<void>((resolve) => {
      this.resolveReady = resolve
    })

    const env = config.env ?? (typeof process !== 'undefined' ? process.env : {})
    const initialUrl = normalizeUrl(config.controlPlaneUrl ?? env.HARNESS_CONTROL_PLANE_URL)
    if (initialUrl) {
      this._controlPlaneUrl = initialUrl
    }

    const staticToken = (config.accessToken ?? env.HARNESS_ACCESS_TOKEN ?? '').trim()
    const pairingCode = (config.pairingCode ?? env.HARNESS_PAIRING_CODE ?? '').trim()

    if (staticToken && initialUrl) {
      const principal: MeshPrincipal = config.principal ?? {
        tenantId: (config.tenantId ?? env.HARNESS_TENANT_ID ?? 'default').trim() || 'default',
        userId: (config.userId ?? env.HARNESS_USER_ID ?? 'local-user').trim() || 'local-user',
        ...(config.displayName ?? env.HARNESS_DISPLAY_NAME
          ? { displayName: (config.displayName ?? env.HARNESS_DISPLAY_NAME ?? '').trim() }
          : {}),
      }
      this.applyCredentials(initialUrl, staticToken, principal, 'static', false)
      this.resolveReady()
    } else if (pairingCode && initialUrl) {
      void this.pairWithCode({
        controlPlaneUrl: initialUrl,
        code: pairingCode,
        nodeId: config.nodeId,
      })
        .catch((err) => {
          resolveContextLogger(ctx).warn('harness-account: startup pairing failed', {
            error: err instanceof Error ? err.message : String(err),
          })
        })
        .finally(() => this.resolveReady())
    } else {
      this.resolveReady()
    }
  }

  get source(): AccountSourceKind {
    return this._source
  }

  current(): MeshPrincipal | null {
    if (!this._principal) return null
    if (this._principal.expiresAt && Date.now() >= this._principal.expiresAt) {
      return null
    }
    return { ...this._principal }
  }

  async getAccessToken(): Promise<string | null> {
    if (!this._accessToken) return null
    if (this._principal?.expiresAt && Date.now() >= this._principal.expiresAt) {
      return null
    }
    return this._accessToken
  }

  controlPlaneUrl(): string {
    return this._controlPlaneUrl
  }

  getSnapshot(): MeshAccountSnapshot {
    const principal = this.current()
    return {
      signedIn: principal !== null && Boolean(this._accessToken),
      controlPlaneUrl: this._controlPlaneUrl,
      principal,
      source: this._source,
    }
  }

  subscribe(listener: (principal: MeshPrincipal | null) => void): () => void {
    this.listeners.add(listener)
    return () => {
      this.listeners.delete(listener)
    }
  }

  /**
   * Applies static credentials (used for static config or manual login).
   */
  setStaticCredentials(params: {
    controlPlaneUrl: string
    accessToken: string
    principal: MeshPrincipal
  }): MeshAccountSnapshot {
    const url = normalizeUrl(params.controlPlaneUrl)
    const token = params.accessToken.trim()
    if (!url) throw new Error('harness-account: controlPlaneUrl is required')
    if (!token) throw new Error('harness-account: accessToken is required')
    this.applyCredentials(url, token, params.principal, 'static', true)
    return this.getSnapshot()
  }

  /**
   * Handles headless credential injection (typically triggered by `harness/credentials-injected`).
   */
  injectCredentials(payload: CredentialsInjected | null): MeshAccountSnapshot {
    if (!payload) {
      return this.signOut()
    }
    const url = normalizeUrl(payload.controlPlaneUrl)
    const token = payload.accessToken.trim()
    if (!url || !token) {
      throw new Error('harness-account: credentials-injected requires controlPlaneUrl and accessToken')
    }
    this.applyCredentials(url, token, payload.principal, 'headless', true)
    return this.getSnapshot()
  }

  /**
   * Exchanges a one-time pairing code with `harness-control` (`POST /v1/pair/exchange`)
   * for a signed Ed25519 node JWT and signs in immediately.
   */
  async pairWithCode(params: {
    controlPlaneUrl: string
    code: string
    nodeId?: string
    ttlSeconds?: number
  }): Promise<MeshAccountSnapshot> {
    const baseUrl = normalizeUrl(params.controlPlaneUrl)
    const code = params.code.trim()
    if (!baseUrl) throw new Error('harness-account: controlPlaneUrl is required for pairing')
    if (!code) throw new Error('harness-account: pairing code is required')

    const res = await this.fetchFn(`${baseUrl}/v1/pair/exchange`, {
      method: 'POST',
      headers: {
        accept: 'application/json',
        'content-type': 'application/json',
      },
      body: JSON.stringify({
        code,
        ...(params.nodeId ? { nodeId: params.nodeId } : {}),
        ...(params.ttlSeconds ? { ttlSeconds: params.ttlSeconds } : {}),
      }),
      signal: AbortSignal.timeout(15_000),
    })

    const rawText = await res.text()
    let parsed: Record<string, unknown> = {}
    if (rawText.trim()) {
      try {
        parsed = JSON.parse(rawText) as Record<string, unknown>
      } catch {
        parsed = {}
      }
    }
    if (!res.ok) {
      const message = typeof parsed.message === 'string' && parsed.message
        ? parsed.message
        : `Pairing exchange failed with HTTP ${res.status}`
      throw Object.assign(new Error(message), { status: res.status, code: parsed.code })
    }

    const token = typeof parsed.token === 'string' ? parsed.token.trim() : ''
    const tenantId = typeof parsed.tenantId === 'string' ? parsed.tenantId.trim() : ''
    const userId = typeof parsed.userId === 'string' ? parsed.userId.trim() : ''
    if (!token || !tenantId || !userId) {
      throw new Error('harness-account: pairing exchange response missing token/tenantId/userId')
    }

    const expiresAt = parseExpiresAtMs(parsed.expiresAt)
    const principal: MeshPrincipal = {
      tenantId,
      userId,
      ...(typeof parsed.subject === 'string' && parsed.subject.trim()
        ? { displayName: parsed.subject.trim() }
        : {}),
      ...(expiresAt !== undefined ? { expiresAt } : {}),
    }

    this.applyCredentials(baseUrl, token, principal, 'pairing', true)
    return this.getSnapshot()
  }

  /**
   * Generates a one-time pairing code from `harness-control` (`POST /v1/pair/start`)
   * using the currently signed-in account credentials.
   */
  async startPairing(ttlSeconds = 300): Promise<PairingStartResponse> {
    const baseUrl = this._controlPlaneUrl
    const token = await this.getAccessToken()
    if (!baseUrl || !token) {
      throw new Error('harness-account: sign in before starting pairing')
    }

    const res = await this.fetchFn(`${baseUrl}/v1/pair/start`, {
      method: 'POST',
      headers: {
        accept: 'application/json',
        'content-type': 'application/json',
        authorization: `Bearer ${token}`,
      },
      body: JSON.stringify({ ttlSeconds }),
      signal: AbortSignal.timeout(15_000),
    })

    const rawText = await res.text()
    let parsed: Record<string, unknown> = {}
    if (rawText.trim()) {
      try {
        parsed = JSON.parse(rawText) as Record<string, unknown>
      } catch {
        parsed = {}
      }
    }
    if (!res.ok) {
      const message = typeof parsed.message === 'string' && parsed.message
        ? parsed.message
        : `Start pairing failed with HTTP ${res.status}`
      throw Object.assign(new Error(message), { status: res.status, code: parsed.code })
    }

    const code = typeof parsed.code === 'string' ? parsed.code.trim() : ''
    const expiresAt = typeof parsed.expiresAt === 'string' ? parsed.expiresAt : ''
    if (!code) {
      throw new Error('harness-account: start pairing response missing code')
    }
    return { code, expiresAt }
  }

  signOut(): MeshAccountSnapshot {
    const wasSignedIn = this._principal !== null || this._accessToken !== null
    this._accessToken = null
    this._principal = null
    this._source = 'none'
    if (wasSignedIn) {
      this.notifyChanged(null)
    }
    return this.getSnapshot()
  }

  private applyCredentials(
    controlPlaneUrl: string,
    accessToken: string,
    principal: MeshPrincipal,
    source: AccountSourceKind,
    emitEvent: boolean,
  ): void {
    this._controlPlaneUrl = controlPlaneUrl
    this._accessToken = accessToken
    this._principal = { ...principal }
    this._source = source
    if (emitEvent) {
      this.notifyChanged(this.current())
    }
  }

  private notifyChanged(principal: MeshPrincipal | null): void {
    for (const listener of [...this.listeners]) {
      try {
        listener(principal)
      } catch {
        // ignore listener error
      }
    }
    this.ctx?.emit?.(MeshEvents.accountChanged, principal)
  }
}

export const name = 'harness-account'
export const provide = MeshServices.account

export function apply(ctx: MeshContextLike, config: HarnessAccountConfig = {}) {
  const account = new HarnessAccountService(ctx, config)
  const disposers: Array<() => void> = []

  const disposeProvide = ctx.provide?.(MeshServices.account, account)
  if (typeof disposeProvide === 'function') {
    disposers.push(disposeProvide)
  }

  // Subscribe to headless credential injection from harness-headless-control
  const offInjected = ctx.on?.(
    MeshEvents.credentialsInjected,
    (payload: CredentialsInjected | null) => {
      account.injectCredentials(payload)
    },
    { global: true },
  )
  if (offInjected) disposers.push(offInjected)

  // Mount host<->client RPC if ctx.connection.fetch is available
  if (ctx.connection?.fetch) {
    const rpc = HarnessAccountRpc.host(ctx)
    disposers.push(
      rpc.handle('getState', () => account.getSnapshot()),
      rpc.handle('configureStatic', (params) => account.setStaticCredentials(params)),
      rpc.handle('pairWithCode', (params) => account.pairWithCode(params)),
      rpc.handle('startPairing', (params) => account.startPairing(params?.ttlSeconds)),
      rpc.handle('signOut', () => account.signOut()),
      () => rpc.destroy(),
    )
  }

  // Emit initial account state if already signed in from static config
  if (account.current()) {
    ctx.emit?.(MeshEvents.accountChanged, account.current())
  }

  return () => {
    for (const dispose of disposers.splice(0)) {
      try {
        dispose()
      } catch {
        // ignore
      }
    }
  }
}

export { HarnessAccountRpc, type MeshAccountSnapshot }
