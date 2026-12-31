/**
 * Neutral L1 control routes:
 *   - POST / DELETE /internal/control/auth
 *   - GET           /internal/control/runtime-state
 *   - POST / DELETE /internal/control/drain
 *   - POST / DELETE /internal/control/sessions/:id/bootstrap
 *   - POST / DELETE /internal/control/bootstrap
 */

import type { IncomingMessage, ServerResponse } from 'node:http'
import {
  MeshEvents,
  getContextService,
  type CredentialsInjected,
  type DshAgentLike,
  type DshWebServerLike,
  type MeshContextLike,
  type MeshPrincipal,
  type SessionBootstrapped,
} from '../../../harness-shared/src/index'
import {
  authorizeControlRequest,
  sendJson,
  sendJsonAndClose,
  type HeadlessControlConfig,
} from './auth-gate'
import type { HeadlessRuntimeTracker } from './runtime-tracker'
import type { HeadlessSessionStore } from './session-store'

const MAX_JSON_BODY_BYTES = 2 * 1024 * 1024

async function readJsonBody(req: IncomingMessage): Promise<Record<string, unknown>> {
  let size = 0
  const chunks: Buffer[] = []
  for await (const chunk of req) {
    const buf = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk)
    size += buf.byteLength
    if (size > MAX_JSON_BODY_BYTES) {
      throw new Error('request body is too large')
    }
    chunks.push(buf)
  }
  if (size === 0) return {}
  const parsed = JSON.parse(Buffer.concat(chunks, size).toString('utf8'))
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    throw new Error('request body must be a JSON object')
  }
  return parsed as Record<string, unknown>
}

function requireNonEmptyString(value: unknown, field: string): string {
  if (typeof value !== 'string' || !value.trim()) {
    throw new Error(`${field} must be a non-empty string`)
  }
  return value.trim()
}

function normalizePrincipal(raw: unknown, fallbackTenant: string): MeshPrincipal {
  const rec = raw && typeof raw === 'object' && !Array.isArray(raw)
    ? (raw as Record<string, unknown>)
    : {}
  const tenantId = String(rec.tenantId ?? rec.tenant ?? fallbackTenant ?? 'default').trim() || 'default'
  const userId = String(rec.userId ?? rec.id ?? rec.ID ?? rec.subject ?? 'headless-user').trim() || 'headless-user'
  const displayName = typeof rec.displayName === 'string' && rec.displayName.trim()
    ? rec.displayName.trim()
    : (typeof rec.name === 'string' && rec.name.trim() ? rec.name.trim() : undefined)
  const expiresAt = typeof rec.expiresAt === 'number' && Number.isFinite(rec.expiresAt)
    ? rec.expiresAt
    : undefined
  return {
    tenantId,
    userId,
    ...(displayName ? { displayName } : {}),
    ...(expiresAt !== undefined ? { expiresAt } : {}),
  }
}

function normalizeMode(raw: unknown): SessionBootstrapped['mode'] {
  if (raw === 'cloud_host' || raw === 'autonomous_agent' || raw === 'standalone_pair') {
    return raw
  }
  return 'autonomous_agent'
}

function hasLiveRuntimeSession(
  ctx: MeshContextLike,
  tracker: HeadlessRuntimeTracker,
  sessionId: string,
): boolean {
  if (tracker.snapshot().activeSessionIds.includes(sessionId)) {
    return true
  }
  const agents = getContextService<{
    get?(id: string): DshAgentLike | undefined
    list?(): Iterable<DshAgentLike>
  }>(ctx, 'agents')
  if (agents) {
    try {
      if (agents.get?.(sessionId)) return true
      if (agents.list) {
        for (const agent of agents.list()) {
          if (String(agent?.session?.id ?? agent?.id ?? '') === sessionId) return true
        }
      }
    } catch {
      // ignore
    }
  }
  const sessions = getContextService<{
    get?(id: string): unknown
    list?(): Iterable<{ id?: unknown }>
  }>(ctx, 'sessions')
  if (sessions) {
    try {
      if (sessions.get?.(sessionId)) return true
      if (sessions.list) {
        for (const session of sessions.list()) {
          if (String(session?.id ?? '') === sessionId) return true
        }
      }
    } catch {
      // ignore
    }
  }
  return false
}

async function isExistingSessionOnInstance(
  ctx: MeshContextLike,
  store: HeadlessSessionStore,
  tracker: HeadlessRuntimeTracker,
  sessionId: string,
): Promise<boolean> {
  await store.open(ctx)
  if (store.resolve(ctx, sessionId) !== undefined) {
    return true
  }
  return hasLiveRuntimeSession(ctx, tracker, sessionId)
}

export function registerControlRoutes(
  ctx: MeshContextLike,
  webServer: DshWebServerLike,
  store: HeadlessSessionStore,
  tracker: HeadlessRuntimeTracker,
  config: HeadlessControlConfig,
): () => void {
  if (typeof webServer.register !== 'function') {
    return () => {}
  }

  const guardControl = (handler: (req: IncomingMessage, res: ServerResponse) => Promise<void> | void) => {
    return (req: IncomingMessage, res: ServerResponse) => {
      const auth = authorizeControlRequest(req, config)
      if (!auth.ok) {
        sendJsonAndClose(res, auth.status, { ok: false, error: auth.error, message: auth.message })
        return
      }
      return Promise.resolve(handler(req, res)).catch((error) => {
        const message = error instanceof Error ? error.message : String(error)
        sendJson(res, 500, { ok: false, error: 'internal_error', message })
      })
    }
  }

  const rejectIfDrainingForSession = async (
    res: ServerResponse,
    sessionId: string | undefined,
  ): Promise<boolean> => {
    if (!tracker.isDraining) return false
    if (sessionId && await isExistingSessionOnInstance(ctx, store, tracker, sessionId)) {
      return false
    }
    sendJsonAndClose(res, 503, {
      ok: false,
      accepted: false,
      error: 'instance_draining',
      message: 'instance is draining; new sessions are not admitted',
    })
    return true
  }

  const handleSessionBootstrap = async (
    req: IncomingMessage,
    res: ServerResponse,
    pathSessionId?: string,
  ) => {
    if (req.method === 'POST') {
      try {
        const body = await readJsonBody(req)
        const rawSid = pathSessionId ?? body.sessionId
        const candidateSid =
          typeof rawSid === 'string' && rawSid.trim().length > 0 && rawSid.length <= 512
            ? rawSid.trim()
            : undefined
        if (await rejectIfDrainingForSession(res, candidateSid)) return

        const sessionId = requireNonEmptyString(rawSid, 'sessionId')
        const mode = normalizeMode(body.mode)
        const locked = body.locked !== undefined ? Boolean(body.locked) : mode === 'autonomous_agent'
        const pluginContext = body.pluginContext ?? {}

        await store.open(ctx)
        const saved = await store.put({
          sessionId,
          mode,
          locked,
          pluginContext,
        })

        const eventPayload: SessionBootstrapped = {
          sessionId: saved.sessionId,
          mode: saved.mode,
          locked: saved.locked,
          pluginContext: saved.pluginContext,
        }
        ctx.emit?.(MeshEvents.sessionBootstrapped, eventPayload)
        tracker.touchActivity()

        sendJson(res, 200, {
          ok: true,
          accepted: true,
          sessionId: saved.sessionId,
          mode: saved.mode,
          locked: saved.locked,
        })
      } catch (error) {
        sendJson(res, 400, {
          ok: false,
          accepted: false,
          error: 'BOOTSTRAP_INVALID',
          message: error instanceof Error ? error.message : String(error),
        })
      }
      return
    }

    if (req.method === 'DELETE') {
      try {
        const url = new URL(req.url ?? '/', 'http://localhost')
        const rawSid = pathSessionId ?? url.searchParams.get('sessionId') ?? (await readJsonBody(req)).sessionId
        const sessionId = requireNonEmptyString(rawSid, 'sessionId')
        await store.open(ctx)
        const deleted = await store.delete(sessionId)
        tracker.touchActivity()
        sendJson(res, 200, { ok: true, deleted, sessionId })
      } catch (error) {
        sendJson(res, 400, {
          ok: false,
          deleted: false,
          error: 'BOOTSTRAP_INVALID',
          message: error instanceof Error ? error.message : String(error),
        })
      }
      return
    }

    sendJson(res, 405, { ok: false, error: 'method_not_allowed' })
  }

  const disposers: Array<() => void> = []

  // 1. POST / DELETE /internal/control/auth
  disposers.push(
    webServer.register({
      kind: 'exact',
      path: '/internal/control/auth',
      handler: guardControl(async (req, res) => {
        if (req.method === 'POST') {
          try {
            const body = await readJsonBody(req)
            const controlPlaneUrl = requireNonEmptyString(
              body.controlPlaneUrl ?? body.cloudUrl,
              'controlPlaneUrl',
            ).replace(/\/+$/, '')
            const accessToken = requireNonEmptyString(body.accessToken, 'accessToken')
            const tenantFallback = typeof body.tenantId === 'string'
              ? body.tenantId
              : (typeof body.tenant === 'string' ? body.tenant : 'default')
            const principal = normalizePrincipal(body.principal ?? body.user, tenantFallback)

            const eventPayload: CredentialsInjected = {
              controlPlaneUrl,
              accessToken,
              principal,
            }
            ctx.emit?.(MeshEvents.credentialsInjected, eventPayload)
            tracker.touchActivity()

            sendJson(res, 200, {
              ok: true,
              signedIn: true,
              controlPlaneUrl,
              principal,
            })
          } catch (error) {
            sendJson(res, 400, {
              ok: false,
              error: 'invalid_auth_payload',
              message: error instanceof Error ? error.message : String(error),
            })
          }
          return
        }

        if (req.method === 'DELETE') {
          ctx.emit?.(MeshEvents.credentialsInjected, null)
          store.clearSecrets()
          tracker.touchActivity()
          sendJson(res, 200, { ok: true, signedIn: false })
          return
        }

        sendJson(res, 405, { ok: false, error: 'method_not_allowed' })
      }),
    }),
  )

  // 2. GET /internal/control/runtime-state
  disposers.push(
    webServer.register({
      kind: 'exact',
      path: '/internal/control/runtime-state',
      handler: guardControl((req, res) => {
        if (req.method !== 'GET') {
          sendJson(res, 405, { ok: false, error: 'method_not_allowed' })
          return
        }
        sendJson(res, 200, tracker.snapshot())
      }),
    }),
  )

  // 3. POST / DELETE /internal/control/drain
  disposers.push(
    webServer.register({
      kind: 'exact',
      path: '/internal/control/drain',
      handler: guardControl((req, res) => {
        if (req.method === 'DELETE') {
          tracker.markDraining(false)
          sendJson(res, 200, { ok: true, draining: false })
          return
        }
        if (req.method !== 'POST') {
          sendJson(res, 405, { ok: false, error: 'method_not_allowed' })
          return
        }
        tracker.markDraining(true)
        const state = tracker.snapshot()
        sendJson(res, 200, {
          ok: true,
          draining: true,
          activeTurns: state.activeTurns,
          activeTerminals: state.activeTerminals,
          activeSessionIds: state.activeSessionIds,
        })
      }),
    }),
  )

  // 4a. POST / DELETE /internal/control/bootstrap
  disposers.push(
    webServer.register({
      kind: 'exact',
      path: '/internal/control/bootstrap',
      handler: guardControl((req, res) => handleSessionBootstrap(req, res)),
    }),
  )

  // 4b. POST / DELETE /internal/control/sessions/:sessionId/bootstrap
  disposers.push(
    webServer.register({
      kind: 'prefix',
      path: '/internal/control/sessions',
      handler: guardControl(async (req, res) => {
        const pathname = new URL(req.url ?? '/', 'http://localhost').pathname
        const match = /^\/internal\/control\/sessions\/([^/]+)\/bootstrap$/.exec(pathname)
        if (!match?.[1]) {
          sendJson(res, 404, { ok: false, error: 'not_found' })
          return
        }
        let decodedSid: string
        try {
          decodedSid = decodeURIComponent(match[1])
        } catch {
          sendJson(res, 400, {
            ok: false,
            accepted: false,
            error: 'BOOTSTRAP_INVALID',
            message: 'Invalid sessionId encoding',
          })
          return
        }
        await handleSessionBootstrap(req, res, decodedSid)
      }),
    }),
  )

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
