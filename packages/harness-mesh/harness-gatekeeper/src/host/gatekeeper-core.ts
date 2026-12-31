import fs from 'node:fs/promises'
import os from 'node:os'
import path from 'node:path'
import {
  resolveGatekeeperSocketPath,
  resolveGatekeeperToken,
  resolveHarnessMode,
  resolveInternalToken,
  resolveSupervisorToken,
} from '../../../harness-shared/src/index'
import {
  evaluateHttpInboundAcl,
  evaluateWsUpgradeAcl,
  isCallerJailed,
  isPathWithinAllowedRoots,
  resolveCanonicalPath,
  type AclPolicyHooks,
  type AclVerdict,
} from './gatekeeper-acl'
import {
  LocalDshAuthResolver,
  nonEmptySecret,
  resolveDirectCaller,
  type DirectAuthOptions,
  type DirectAuthPolicy,
  type DirectAuthResult,
} from './gatekeeper-auth'
import {
  forwardHttpToLocalDsh,
  openUpstreamWsBridge,
  type ForwardHttpCallbacks,
  type OpenUpstreamWsCallbacks,
  type UpstreamWsBridge,
} from './gatekeeper-forwarder'
import { GatekeeperScopeRegistry } from './gatekeeper-scope'
import {
  NOOP_LOGGER,
  type CallerContext,
  type GatekeeperConfig,
  type GatekeeperConnectionLike,
  type GatekeeperLogger,
  type GatekeeperWebServerLike,
} from './gatekeeper-types'

const MAX_JSON_INSPECT_BYTES = 2 * 1024 * 1024

export interface GatekeeperHttpInput {
  readonly caller: CallerContext
  readonly method: string
  readonly path: string
  readonly headers: Record<string, string | string[] | undefined>
  readonly bufferedBody?: Buffer
  readonly bodyStream?: AsyncIterable<Uint8Array>
  readonly signal?: AbortSignal
}

export interface GatekeeperWsInput {
  readonly caller: CallerContext
  readonly path: string
  readonly protocols?: string[]
}

export interface GatekeeperDirectoryEntry {
  readonly name: string
  readonly path: string
  readonly isDirectory: boolean
}

function headerValue(headers: Record<string, string | string[] | undefined>, name: string): string | undefined {
  const lower = name.toLowerCase()
  for (const [k, v] of Object.entries(headers)) {
    if (k.toLowerCase() !== lower) continue
    if (typeof v === 'string') return v
    if (Array.isArray(v) && v.length > 0) return v[0]
  }
  return undefined
}

function shouldInspectJsonBody(
  method: string,
  rawPath: string,
  headers: Record<string, string | string[] | undefined>,
): boolean {
  const m = method.toUpperCase()
  if (m === 'GET' || m === 'HEAD' || m === 'OPTIONS') return false
  const ct = headerValue(headers, 'content-type')?.toLowerCase() ?? ''
  if (ct.includes('application/json')) return true
  const pathname = rawPath.split('?')[0] ?? rawPath
  if (
    pathname === '/sidebar/upload'
    || pathname === '/sidebar/write'
    || pathname === '/sidebar/file'
    || pathname === '/sidebar/archive'
  ) {
    return false
  }
  if ((pathname === '/api' || pathname.startsWith('/api/') || pathname.startsWith('/sidebar/api/')) && !ct) {
    return true
  }
  return false
}

async function readStreamUpTo(stream: AsyncIterable<Uint8Array>, maxBytes: number): Promise<Buffer> {
  const chunks: Buffer[] = []
  let total = 0
  for await (const chunk of stream) {
    total += chunk.byteLength
    if (total > maxBytes) {
      throw Object.assign(new Error(`JSON request body exceeds ${maxBytes} bytes`), { status: 413 })
    }
    if (chunk.byteLength > 0) {
      chunks.push(Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk))
    }
  }
  return chunks.length === 1 ? chunks[0]! : Buffer.concat(chunks, total)
}

function sendJsonError(
  callbacks: ForwardHttpCallbacks,
  status: number,
  code: string,
  message: string,
): void {
  const body = Buffer.from(JSON.stringify({ ok: false, error: { code, message } }), 'utf8')
  callbacks.onHead({
    status,
    statusText: status === 401 ? 'Unauthorized' : (status === 403 ? 'Forbidden' : 'Error'),
    headers: {
      'content-type': 'application/json; charset=utf-8',
      'content-length': String(body.byteLength),
      'cache-control': 'no-store',
    },
    hasBody: true,
  })
  Promise.resolve(callbacks.onChunk(body))
    .then(() => callbacks.onEnd())
    .catch((err) => callbacks.onError(err instanceof Error ? err : new Error(String(err))))
}

export class GatekeeperCore {
  readonly config: GatekeeperConfig
  readonly logger: GatekeeperLogger
  readonly authResolver: LocalDshAuthResolver
  readonly scopes = new GatekeeperScopeRegistry()

  constructor(
    config: GatekeeperConfig = {},
    providers?: {
      getWebServer?: () => GatekeeperWebServerLike | undefined
      getConnection?: () => GatekeeperConnectionLike | undefined
    },
  ) {
    this.config = config
    this.logger = config.logger ?? NOOP_LOGGER
    this.authResolver = new LocalDshAuthResolver(config, providers)
  }

  get policyHooks(): AclPolicyHooks {
    return {
      ...(this.config.isAdmissionPaused ? { isAdmissionPaused: this.config.isAdmissionPaused } : {}),
      ...(this.config.isSessionLocked ? { isSessionLocked: this.config.isSessionLocked } : {}),
      ...(this.config.extraSupervisorPrefixes ? { extraSupervisorPrefixes: this.config.extraSupervisorPrefixes } : {}),
    }
  }

  get directToken(): string | undefined {
    return resolveGatekeeperToken(this.config.directToken)
  }

  get supervisorToken(): string | undefined {
    return resolveSupervisorToken(this.config.supervisorToken)
  }

  get internalToken(): string | undefined {
    return resolveInternalToken(this.config.internalToken)
  }

  get socketPath(): string | undefined {
    return resolveGatekeeperSocketPath(this.config.socketPath)
  }

  get mode(): string | undefined {
    return resolveHarnessMode(this.config.mode)
  }

  get directOwnerToken(): string | undefined {
    return (
      nonEmptySecret(this.config.directOwnerToken)
      ?? nonEmptySecret(process.env.HARNESS_GATEKEEPER_OWNER_TOKEN)
    )
  }

  get directAuthPolicy(): DirectAuthPolicy {
    const envRoots = (process.env.HARNESS_GATEKEEPER_ALLOWED_ROOTS ?? '')
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean)
    const explicitOwner = this.directOwnerToken
    const ownerToken = explicitOwner ?? (this.mode === 'cloud_host' ? this.directToken : undefined)
    return {
      appToken: this.directToken,
      ownerToken,
      supervisorToken: this.supervisorToken,
      scopeSigningKey: this.config.directScopeSigningKey ?? process.env.HARNESS_GATEKEEPER_SCOPE_KEY,
      allowedRoots: this.config.directAllowedRoots ?? (envRoots.length > 0 ? envRoots : undefined),
      unjailed: this.config.directUnjailed ?? process.env.HARNESS_GATEKEEPER_UNJAILED === '1',
      allowTerminal: this.config.directAllowTerminal === true,
      allowConfigSync: this.config.directAllowConfigSync === true,
    }
  }

  authenticateDirectRequest(
    headers: Record<string, string | string[] | undefined>,
    options?: DirectAuthOptions,
  ): DirectAuthResult {
    return resolveDirectCaller(headers, this.directAuthPolicy, options)
  }

  async handleHttp(input: GatekeeperHttpInput, callbacks: ForwardHttpCallbacks): Promise<void> {
    let bufferedBody = input.bufferedBody
    let bodyStream = input.bodyStream
    let parsedJsonBody: unknown

    if (input.caller.role !== 'supervisor' && shouldInspectJsonBody(input.method, input.path, input.headers)) {
      if (bufferedBody === undefined && bodyStream) {
        try {
          bufferedBody = await readStreamUpTo(bodyStream, MAX_JSON_INSPECT_BYTES)
          bodyStream = undefined
        } catch (err) {
          const status = typeof (err as { status?: unknown })?.status === 'number'
            ? (err as { status: number }).status
            : 400
          sendJsonError(
            callbacks,
            status,
            'gatekeeper/body-read-failed',
            err instanceof Error ? err.message : String(err),
          )
          return
        }
      }
      if (bufferedBody && bufferedBody.byteLength > 0) {
        try {
          parsedJsonBody = JSON.parse(bufferedBody.toString('utf8'))
        } catch {
          // Non-JSON payload; proceed with URL/header ACL
        }
      }
    }

    const scope = this.scopes.forCaller(input.caller)
    const verdict: AclVerdict = evaluateHttpInboundAcl({
      caller: input.caller,
      method: input.method,
      rawPath: input.path,
      parsedJsonBody,
      scope,
      hooks: this.policyHooks,
    })

    if (!verdict.allowed) {
      this.logger.warn?.('harness-gatekeeper: HTTP request blocked by ACL', {
        role: input.caller.role,
        peerId: input.caller.peerId,
        method: input.method,
        path: input.path,
        code: verdict.code,
      })
      sendJsonError(callbacks, verdict.status, verdict.code, verdict.message)
      return
    }

    const injectedInternalToken =
      input.caller.role === 'supervisor' && input.caller.transport === 'direct-uds'
        ? this.internalToken
        : undefined

    await forwardHttpToLocalDsh(
      this.authResolver,
      {
        caller: input.caller,
        method: input.method,
        path: input.path,
        headers: input.headers,
        bufferedBody,
        bodyStream,
        signal: input.signal,
        scope,
        ...(verdict.capture ? { capture: verdict.capture } : {}),
        ...(injectedInternalToken ? { internalToken: injectedInternalToken } : {}),
      },
      callbacks,
    )
  }

  async handleWebSocket(
    input: GatekeeperWsInput,
    callbacks: OpenUpstreamWsCallbacks,
  ): Promise<UpstreamWsBridge | null> {
    const scope = this.scopes.forCaller(input.caller)
    const verdict = evaluateWsUpgradeAcl(input.caller, input.path, scope)
    if (!verdict.allowed) {
      this.logger.warn?.('harness-gatekeeper: WS upgrade blocked by ACL', {
        role: input.caller.role,
        peerId: input.caller.peerId,
        path: input.path,
        code: verdict.code,
      })
      callbacks.onError(verdict.status, verdict.message)
      return null
    }

    return await openUpstreamWsBridge(
      this.authResolver,
      {
        caller: input.caller,
        path: input.path,
        protocols: input.protocols,
        scope,
        hooks: this.policyHooks,
        ...(this.config.wsMaxOutboundQueueBytes !== undefined
          ? { maxOutboundQueueBytes: this.config.wsMaxOutboundQueueBytes }
          : {}),
      },
      callbacks,
    )
  }

  async listDirectory(
    caller: CallerContext,
    targetDir?: string,
  ): Promise<{ path: string; entries: GatekeeperDirectoryEntry[] }> {
    const defaultDir = caller.allowedRoots?.[0] ?? os.homedir()
    const candidate = targetDir && targetDir.trim() ? targetDir.trim() : defaultDir
    const canonical = resolveCanonicalPath(candidate, defaultDir)

    if (isCallerJailed(caller)) {
      const roots = caller.allowedRoots ?? []
      if (!isPathWithinAllowedRoots(canonical, roots)) {
        throw Object.assign(new Error(`Path "${candidate}" escapes allowedRoots`), {
          status: 403,
          code: 'gatekeeper/path-jail',
        })
      }
    }

    const dirents = await fs.readdir(canonical, { withFileTypes: true })
    const entries: GatekeeperDirectoryEntry[] = dirents
      .filter((d) => !d.name.startsWith('.'))
      .map((d) => ({
        name: d.name,
        path: path.join(canonical, d.name),
        isDirectory: d.isDirectory(),
      }))
      .sort((a, b) => Number(b.isDirectory) - Number(a.isDirectory) || a.name.localeCompare(b.name))
    return { path: canonical, entries }
  }

  async mkdirDirectory(caller: CallerContext, parentDir: string, name: string): Promise<{ path: string }> {
    if (!name || /[/\\\0]/.test(name) || name === '.' || name === '..') {
      throw Object.assign(new Error('Invalid directory name'), { status: 400 })
    }
    const target = path.join(resolveCanonicalPath(parentDir), name)
    if (isCallerJailed(caller)) {
      const roots = caller.allowedRoots ?? []
      if (!isPathWithinAllowedRoots(target, roots)) {
        throw Object.assign(new Error(`Path "${target}" escapes allowedRoots`), {
          status: 403,
          code: 'gatekeeper/path-jail',
        })
      }
    }
    await fs.mkdir(target, { recursive: false })
    return { path: target }
  }
}
