import { createHmac, timingSafeEqual } from 'node:crypto'
import http from 'node:http'
import https from 'node:https'
import path from 'node:path'
import {
  HARNESS_SECRETS_SYMBOL,
  nonEmptySecret,
  readHarnessSecrets,
  type HarnessFd3Secrets,
} from '../../../harness-shared/src/index'
import { constantTimeTokenEqual } from '../shared/v2-session'
import { resolveCanonicalRootStrict } from './gatekeeper-acl'
import type {
  CallerContext,
  GatekeeperConfig,
  GatekeeperConnectionLike,
  GatekeeperNetworkLike,
  GatekeeperTransportKind,
  GatekeeperWebServerLike,
  LocalDshTarget,
} from './gatekeeper-types'

export { HARNESS_SECRETS_SYMBOL, nonEmptySecret, readHarnessSecrets, type HarnessFd3Secrets }

export type DirectAuthResult =
  | { readonly ok: true; readonly caller: CallerContext }
  | { readonly ok: false; readonly status: 401 | 403; readonly reason: string }

export interface DirectAuthOptions {
  readonly isUnixSocket?: boolean
}

type DelegableGatekeeperRole = 'owner' | 'app_locked' | 'guest'

export interface DirectAuthPolicy {
  readonly appToken?: string
  readonly ownerToken?: string
  readonly supervisorToken?: string
  readonly scopeSigningKey?: string
  readonly allowedRoots?: readonly string[]
  readonly unjailed?: boolean
  readonly allowTerminal?: boolean
  readonly allowConfigSync?: boolean
}

export interface SignedScopeClaims {
  readonly role?: DelegableGatekeeperRole
  readonly userId?: string
  readonly peerId?: string
  readonly allowedRoots?: string[]
  readonly allowedWorkspaces?: string[]
  readonly allowedSessionIds?: string[]
  readonly allowTerminal?: boolean
  readonly unjailed?: boolean
  readonly allowConfigSync?: boolean
  readonly exp?: number
}

const ROLE_RANK: Record<DelegableGatekeeperRole, number> = { guest: 1, app_locked: 2, owner: 3 }

function firstHeader(headers: Record<string, string | string[] | undefined>, name: string): string | undefined {
  const lower = name.toLowerCase()
  for (const [k, v] of Object.entries(headers)) {
    if (k.toLowerCase() !== lower) continue
    if (typeof v === 'string') return v
    if (Array.isArray(v) && v.length > 0) return v[0]
  }
  return undefined
}

function parseListHeader(raw: string | undefined): string[] | undefined {
  if (!raw || !raw.trim()) return undefined
  const trimmed = raw.trim()
  if (trimmed.startsWith('[')) {
    try {
      const parsed = JSON.parse(trimmed)
      if (Array.isArray(parsed)) {
        const list = parsed.filter((item): item is string => typeof item === 'string' && item.trim().length > 0)
        return list.length > 0 ? list : undefined
      }
    } catch {
      // fall through
    }
  }
  const items = trimmed
    .split(',')
    .map((s) => s.trim())
    .filter((s) => s.length > 0)
  return items.length > 0 ? items : undefined
}

function parseBoolHeader(raw: string | undefined): boolean | undefined {
  if (raw === undefined) return undefined
  const v = raw.trim().toLowerCase()
  if (v === '1' || v === 'true' || v === 'yes') return true
  if (v === '0' || v === 'false' || v === 'no') return false
  return undefined
}

function isDelegableRole(value: unknown): value is DelegableGatekeeperRole {
  return value === 'owner' || value === 'app_locked' || value === 'guest'
}

function isCanonicalWithinRoots(canonicalCandidate: string, canonicalRoots: readonly string[]): boolean {
  return canonicalRoots.some((root) => {
    if (canonicalCandidate === root) return true
    return canonicalCandidate.startsWith(root.endsWith(path.sep) ? root : `${root}${path.sep}`)
  })
}

function canonicalizeRootList(roots: readonly string[]): { ok: true; canonical: string[] } | { ok: false; invalidRoot: string } {
  const canonical: string[] = []
  for (const raw of roots) {
    const resolved = resolveCanonicalRootStrict(raw)
    if (!resolved) {
      return { ok: false, invalidRoot: raw }
    }
    canonical.push(resolved)
  }
  return { ok: true, canonical }
}

function stringList(value: unknown): string[] | undefined {
  if (!Array.isArray(value)) return undefined
  const list = value.filter((item): item is string => typeof item === 'string' && item.trim().length > 0)
  return list.length > 0 ? list : undefined
}

export function signDirectScope(claims: SignedScopeClaims, key: string): { scope: string; signature: string } {
  const scope = Buffer.from(JSON.stringify(claims), 'utf8').toString('base64url')
  const signature = createHmac('sha256', key).update(scope).digest('hex')
  return { scope, signature }
}

function verifySignedScope(
  headers: Record<string, string | string[] | undefined>,
  key: string | undefined,
): { ok: true; claims?: SignedScopeClaims } | { ok: false; reason: string } {
  const scope = firstHeader(headers, 'x-harness-scope')?.trim()
  const signature = firstHeader(headers, 'x-harness-scope-signature')?.trim()
  if (!scope && !signature) return { ok: true }
  if (!key) return { ok: false, reason: 'Signed scope headers are not accepted (no signing key configured)' }
  if (!scope || !signature || !/^[0-9a-f]{64}$/i.test(signature)) {
    return { ok: false, reason: 'Malformed signed scope headers' }
  }
  const expected = createHmac('sha256', key).update(scope).digest()
  const provided = Buffer.from(signature, 'hex')
  if (provided.byteLength !== expected.byteLength || !timingSafeEqual(provided, expected)) {
    return { ok: false, reason: 'Invalid scope signature' }
  }
  let claims: SignedScopeClaims
  try {
    claims = JSON.parse(Buffer.from(scope, 'base64url').toString('utf8')) as SignedScopeClaims
  } catch {
    return { ok: false, reason: 'Malformed signed scope payload' }
  }
  if (!claims || typeof claims !== 'object') return { ok: false, reason: 'Malformed signed scope payload' }
  if (typeof claims.exp === 'number') {
    const expMs = claims.exp < 1e12 ? claims.exp * 1000 : claims.exp
    if (Date.now() > expMs) return { ok: false, reason: 'Signed scope has expired' }
  }
  if (claims.role !== undefined && !isDelegableRole(claims.role)) {
    return { ok: false, reason: 'Signed scope carries an unsupported role' }
  }
  return { ok: true, claims }
}

function normalizePolicy(policy: string | undefined | DirectAuthPolicy): DirectAuthPolicy {
  if (typeof policy === 'string' || policy === undefined) {
    return { appToken: policy }
  }
  return policy
}

export function resolveDirectCaller(
  headers: Record<string, string | string[] | undefined>,
  policyOrToken: string | undefined | DirectAuthPolicy,
  options?: DirectAuthOptions,
): DirectAuthResult {
  const policy = normalizePolicy(policyOrToken)
  const isUnixSocket = options?.isUnixSocket === true
  const transport: GatekeeperTransportKind = isUnixSocket ? 'direct-uds' : 'direct-http'

  if (!policy.appToken && !policy.ownerToken && !policy.supervisorToken) {
    return { ok: false, status: 401, reason: 'Gatekeeper direct token is not configured' }
  }

  let providedToken: string | undefined
  const authHeader = firstHeader(headers, 'authorization')
  if (authHeader) {
    const match = /^Bearer\s+(.+)$/i.exec(authHeader.trim())
    if (match?.[1]) {
      providedToken = match[1].trim()
    }
  }
  if (!providedToken) {
    providedToken = firstHeader(headers, 'x-harness-token')?.trim()
  }
  if (!providedToken) {
    return { ok: false, status: 401, reason: 'Missing or invalid bearer token' }
  }

  const matchesSupervisor = Boolean(
    policy.supervisorToken && constantTimeTokenEqual(providedToken, policy.supervisorToken),
  )
  const matchesOwner = Boolean(
    policy.ownerToken && constantTimeTokenEqual(providedToken, policy.ownerToken),
  )
  const matchesApp = Boolean(
    policy.appToken && constantTimeTokenEqual(providedToken, policy.appToken),
  )

  if (matchesSupervisor) {
    if (matchesApp || matchesOwner) {
      return {
        ok: false,
        status: 403,
        reason: 'Supervisor token must be cryptographically distinct from gatekeeperToken and ownerToken',
      }
    }
    if (!isUnixSocket) {
      return {
        ok: false,
        status: 403,
        reason: 'Supervisor role is strictly restricted to local Unix domain socket (direct-uds) transport',
      }
    }
    const rawRole = firstHeader(headers, 'x-harness-role')?.trim().toLowerCase()
    if (rawRole && rawRole !== 'supervisor') {
      return {
        ok: false,
        status: 403,
        reason: `Supervisor token cannot assume data-plane X-Harness-Role "${rawRole}"`,
      }
    }
    const userId = firstHeader(headers, 'x-harness-user-id')?.trim() || 'harness-supervisor'
    const peerId = firstHeader(headers, 'x-harness-peer-id')?.trim() || 'harness-supervisor'
    return {
      ok: true,
      caller: {
        role: 'supervisor',
        peerId,
        userId,
        transport: 'direct-uds',
        allowTerminal: false,
      },
    }
  }

  let credentialRole: DelegableGatekeeperRole
  if (matchesOwner) {
    credentialRole = 'owner'
  } else if (matchesApp) {
    credentialRole = 'app_locked'
  } else {
    return { ok: false, status: 401, reason: 'Missing or invalid bearer token' }
  }

  const signed = verifySignedScope(headers, policy.scopeSigningKey)
  if (!signed.ok) {
    return { ok: false, status: 401, reason: signed.reason }
  }
  const claims = signed.claims
  const ceilingRole: DelegableGatekeeperRole = claims?.role ?? credentialRole

  const rawRoleHeader = firstHeader(headers, 'x-harness-role')
  const requested = (rawRoleHeader ?? ceilingRole).trim().toLowerCase()
  if (!isDelegableRole(requested)) {
    return { ok: false, status: 403, reason: `Unsupported X-Harness-Role: ${requested}` }
  }
  if (ROLE_RANK[requested] > ROLE_RANK[ceilingRole]) {
    return {
      ok: false,
      status: 403,
      reason: `X-Harness-Role "${requested}" exceeds the role bound to this credential ("${ceilingRole}")`,
    }
  }
  const role: DelegableGatekeeperRole = requested

  const userId = claims?.userId?.trim() || firstHeader(headers, 'x-harness-user-id')?.trim() || `direct-${role}`
  const peerId = claims?.peerId?.trim() || firstHeader(headers, 'x-harness-peer-id')?.trim() || userId
  const disableTerminal = parseBoolHeader(firstHeader(headers, 'x-harness-disable-terminal')) === true

  if (role === 'owner') {
    return {
      ok: true,
      caller: {
        role,
        peerId,
        userId,
        transport,
        allowTerminal: !disableTerminal,
      },
    }
  }

  const headerRoots = parseListHeader(firstHeader(headers, 'x-harness-allowed-roots'))
  const headerWorkspaces = parseListHeader(firstHeader(headers, 'x-harness-allowed-workspaces'))
  const headerSessions = parseListHeader(firstHeader(headers, 'x-harness-allowed-sessions'))

  const baseRoots = stringList(claims?.allowedRoots) ?? (policy.allowedRoots ? [...policy.allowedRoots] : undefined)
  let unjailed = role === 'app_locked' && (claims ? claims.unjailed === true : policy.unjailed === true)
  let canonicalBaseRoots: string[] | undefined
  if (baseRoots && baseRoots.length > 0) {
    const baseResult = canonicalizeRootList(baseRoots)
    if (!baseResult.ok) {
      return {
        ok: false,
        status: 403,
        reason: `Configured allowedRoots entry "${baseResult.invalidRoot}" could not be canonicalized`,
      }
    }
    canonicalBaseRoots = baseResult.canonical
  }

  let allowedRoots = canonicalBaseRoots
  if (headerRoots) {
    const headerResult = canonicalizeRootList(headerRoots)
    if (!headerResult.ok) {
      return {
        ok: false,
        status: 403,
        reason: `X-Harness-Allowed-Roots "${headerResult.invalidRoot}" is invalid or contains an unresolvable symlink`,
      }
    }
    if (canonicalBaseRoots && canonicalBaseRoots.length > 0) {
      const escapingIdx = headerResult.canonical.findIndex(
        (canonicalCandidate) => !isCanonicalWithinRoots(canonicalCandidate, canonicalBaseRoots!),
      )
      if (escapingIdx >= 0) {
        return {
          ok: false,
          status: 403,
          reason: `X-Harness-Allowed-Roots "${headerRoots[escapingIdx]!}" exceeds server-configured roots`,
        }
      }
      allowedRoots = headerResult.canonical
    } else if (unjailed) {
      allowedRoots = headerResult.canonical
      unjailed = false
    } else {
      return {
        ok: false,
        status: 403,
        reason: 'X-Harness-Allowed-Roots is not permitted when no server allowedRoots are configured',
      }
    }
  }

  const allowedSessionIds = stringList(claims?.allowedSessionIds) ?? (unjailed ? headerSessions : undefined)
  const allowedWorkspaces = stringList(claims?.allowedWorkspaces) ?? (unjailed ? headerWorkspaces : undefined)

  const grantTerminal = claims
    ? claims.allowTerminal === true
    : (role === 'app_locked' && policy.allowTerminal === true)
  const allowConfigSync = role === 'app_locked'
    && (claims ? claims.allowConfigSync === true : policy.allowConfigSync === true)

  return {
    ok: true,
    caller: {
      role,
      peerId,
      userId,
      transport,
      ...(allowedRoots ? { allowedRoots } : {}),
      ...(allowedWorkspaces ? { allowedWorkspaces } : {}),
      ...(allowedSessionIds ? { allowedSessionIds } : {}),
      allowTerminal: grantTerminal && !disableTerminal,
      ...(unjailed ? { unjailed: true } : {}),
      ...(allowConfigSync ? { allowConfigSync: true } : {}),
    },
  }
}

export async function resolveDeviceNetCaller(
  peerDeviceNetId: string,
  network: GatekeeperNetworkLike,
  customResolver?: GatekeeperConfig['resolveDeviceNetCaller'],
): Promise<CallerContext> {
  network.assertInboundAllowed(peerDeviceNetId)
  if (customResolver) {
    const resolved = await customResolver(peerDeviceNetId)
    if (resolved.role === 'supervisor') {
      throw Object.assign(
        new Error('Supervisor role is strictly forbidden on DeviceNet v2 transport'),
        { status: 403, code: 'gatekeeper/supervisor-uds-only' },
      )
    }
    return resolved
  }
  return {
    role: 'owner',
    peerId: peerDeviceNetId,
    userId: peerDeviceNetId,
    transport: 'devicenet-v2',
    allowTerminal: true,
  }
}

export class LocalDshAuthResolver {
  private readonly config: GatekeeperConfig
  private readonly getWebServer: () => GatekeeperWebServerLike | undefined
  private readonly getConnection: () => GatekeeperConnectionLike | undefined
  private cachedCookie: { origin: string; cookie: string } | null = null
  private inflightMint: Promise<string | undefined> | null = null

  constructor(
    config: GatekeeperConfig,
    providers?: {
      getWebServer?: () => GatekeeperWebServerLike | undefined
      getConnection?: () => GatekeeperConnectionLike | undefined
    },
  ) {
    this.config = config
    this.getWebServer = providers?.getWebServer ?? (() => undefined)
    this.getConnection = providers?.getConnection ?? (() => undefined)
  }

  invalidateCookie(): void {
    this.cachedCookie = null
  }

  async resolve(options?: { forceRefreshCookie?: boolean }): Promise<LocalDshTarget> {
    if (this.config.resolveLocalDshTarget) {
      return await this.config.resolveLocalDshTarget()
    }

    const baseUrlStr =
      this.config.localDshBaseUrl
      ?? process.env.HARNESS_LOCAL_DSH_URL
      ?? this.discoverOriginFromCordis()

    if (!baseUrlStr) {
      throw new Error('Gatekeeper: unable to discover local DSH HTTP server URL')
    }

    const parsed = new URL(baseUrlStr)
    const protocol: 'http:' | 'https:' = parsed.protocol === 'https:' ? 'https:' : 'http:'
    const hostname = parsed.hostname === 'localhost' ? '127.0.0.1' : parsed.hostname
    const port = parsed.port ? Number(parsed.port) : (protocol === 'https:' ? 443 : 80)
    const hostHeader = `${hostname}:${port}`
    const origin = `${protocol}//${hostHeader}`

    if (this.config.localDshCookie) {
      return { origin, protocol, hostname, port, hostHeader, cookie: this.config.localDshCookie }
    }

    if (options?.forceRefreshCookie) {
      this.cachedCookie = null
    }

    if (this.cachedCookie && this.cachedCookie.origin === origin) {
      return { origin, protocol, hostname, port, hostHeader, cookie: this.cachedCookie.cookie }
    }

    const cookie = await this.mintLocalCookie(origin, protocol, hostname, port, hostHeader)
    return {
      origin,
      protocol,
      hostname,
      port,
      hostHeader,
      ...(cookie ? { cookie } : {}),
    }
  }

  private discoverOriginFromCordis(): string | undefined {
    const webServer = this.getWebServer()
    if (!webServer) return undefined
    try {
      return webServer.getOrigin()
    } catch {
      if (webServer.port) {
        const host = webServer.host === '::1' ? '[::1]' : (webServer.host || '127.0.0.1')
        return `${webServer.protocol}//${host}:${webServer.port}`
      }
      return undefined
    }
  }

  private async mintLocalCookie(
    origin: string,
    protocol: 'http:' | 'https:',
    hostname: string,
    port: number,
    hostHeader: string,
  ): Promise<string | undefined> {
    const authUrl = this.resolveAuthenticatedIndexUrl(origin)
    if (!authUrl) return undefined

    if (this.inflightMint) {
      return this.inflightMint
    }

    const task = (async (): Promise<string | undefined> => {
      try {
        const url = new URL(authUrl)
        const requestMod = protocol === 'https:' ? https : http
        const setCookies = await new Promise<string[]>((resolve, reject) => {
          const req = requestMod.request(
            {
              hostname,
              port,
              method: 'GET',
              path: `${url.pathname}${url.search}`,
              headers: { host: hostHeader, origin },
              timeout: 5_000,
            },
            (res) => {
              const raw = res.headers['set-cookie']
              res.resume()
              resolve(Array.isArray(raw) ? raw : (raw ? [raw] : []))
            },
          )
          req.on('timeout', () => req.destroy(new Error('local DSH cookie mint timed out')))
          req.on('error', reject)
          req.end()
        })

        const pairs = setCookies
          .map((line) => line.split(';')[0]?.trim())
          .filter((pair): pair is string => Boolean(pair && pair.includes('=')))

        if (pairs.length === 0) return undefined
        const cookie = pairs.join('; ')
        this.cachedCookie = { origin, cookie }
        return cookie
      } catch {
        return undefined
      }
    })().finally(() => {
      if (this.inflightMint === task) {
        this.inflightMint = null
      }
    })

    this.inflightMint = task
    return task
  }

  private resolveAuthenticatedIndexUrl(origin: string): string | undefined {
    if (this.config.localDshLaunchToken) {
      const url = new URL(origin)
      url.searchParams.set('token', this.config.localDshLaunchToken)
      return url.href
    }
    const connection = this.getConnection()
    if (connection && typeof connection.authenticatedUrl === 'function') {
      try {
        return connection.authenticatedUrl(origin)
      } catch {
        return undefined
      }
    }
    return undefined
  }
}
