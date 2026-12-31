/**
 * Session parentSession lineage tracking and resolution (max depth 8, cycle-safe).
 * Depends only on Cordis Context shape and DSH native session/agent events.
 */

import {
  getContextService,
  type DshAgentLike,
  type DshSessionLike,
  type MeshContextLike,
} from './cordis'

export const MAX_PARENT_SESSION_DEPTH = 8

type AgentsServiceLike = {
  get?(id: string): DshAgentLike | undefined
  list?(): Iterable<DshAgentLike>
}

type SessionsServiceLike = {
  get?(id: string): DshSessionLike | undefined
  list?(): Iterable<DshSessionLike>
}

const trackedParentsByContext = new WeakMap<object, Map<string, string>>()
const boundContexts = new WeakSet<object>()

function normalizeSessionId(value: unknown): string | undefined {
  if (typeof value !== 'string') return undefined
  const trimmed = value.trim()
  return trimmed.length > 0 ? trimmed : undefined
}

function getContextParentMap(ctx: MeshContextLike): Map<string, string> {
  let map = trackedParentsByContext.get(ctx)
  if (!map) {
    map = new Map<string, string>()
    trackedParentsByContext.set(ctx, map)
  }
  return map
}

/** Record an explicit child -> parent session relationship on a Cordis context. */
export function recordParentSession(
  ctx: MeshContextLike | undefined,
  childSessionId: string,
  parentSessionId: string,
): void {
  if (!ctx) return
  const child = normalizeSessionId(childSessionId)
  const parent = normalizeSessionId(parentSessionId)
  if (!child || !parent || child === parent) return
  getContextParentMap(ctx).set(child, parent)
}

/**
 * Subscribe to `agent/created` and `session/created` so child -> parentSession
 * edges survive even if the parent agent/session is later unloaded.
 */
export function bindSessionLineageTracking(ctx: MeshContextLike): () => void {
  if (boundContexts.has(ctx)) return () => {}
  boundContexts.add(ctx)
  const map = getContextParentMap(ctx)

  const recordFromSession = (session: DshSessionLike | undefined) => {
    const childId = normalizeSessionId(session?.id)
    const parentId = normalizeSessionId(session?.header?.parentSession)
    if (childId && parentId && childId !== parentId) {
      map.set(childId, parentId)
    }
  }

  const agents = getContextService<AgentsServiceLike>(ctx, 'agents')
  if (agents?.list) {
    try {
      for (const agent of agents.list()) {
        recordFromSession(agent?.session)
      }
    } catch {
      // ignore if service not ready
    }
  }
  const sessions = getContextService<SessionsServiceLike>(ctx, 'sessions')
  if (sessions?.list) {
    try {
      for (const session of sessions.list()) {
        recordFromSession(session)
      }
    } catch {
      // ignore if service not ready
    }
  }

  const offAgent = ctx.on?.(
    'agent/created',
    (payload: { agent?: DshAgentLike }) => {
      recordFromSession(payload?.agent?.session)
    },
    { global: true },
  )
  const offSession = ctx.on?.(
    'session/created',
    (session: DshSessionLike) => {
      recordFromSession(session)
    },
    { global: true },
  )

  return () => {
    offAgent?.()
    offSession?.()
    boundContexts.delete(ctx)
  }
}

/**
 * Resolve the direct `parentSession` ID of `sessionId` by inspecting:
 * 1. An optional direct `agent` reference
 * 2. Live `ctx.agents`
 * 3. Live `ctx.sessions`
 * 4. Recorded lineage map from `agent/created` / `session/created`
 */
export function resolveParentSessionId(
  ctx: MeshContextLike | undefined,
  sessionId: string,
  directAgent?: DshAgentLike,
): string | undefined {
  const currentId = normalizeSessionId(sessionId)
  if (!currentId) return undefined

  if (directAgent) {
    const directId = normalizeSessionId(directAgent.session?.id ?? directAgent.id)
    if (directId === currentId) {
      const fromDirect = normalizeSessionId(directAgent.session?.header?.parentSession)
      if (fromDirect) {
        recordParentSession(ctx, currentId, fromDirect)
        return fromDirect
      }
    }
  }

  if (ctx) {
    const agents = getContextService<AgentsServiceLike>(ctx, 'agents')
    if (agents) {
      let matchedAgent: DshAgentLike | undefined
      try {
        matchedAgent = agents.get?.(currentId)
      } catch {
        // fallback to list
      }
      if (!matchedAgent && agents.list) {
        try {
          for (const candidate of agents.list()) {
            const cid = normalizeSessionId(candidate?.session?.id ?? candidate?.id)
            if (cid === currentId) {
              matchedAgent = candidate
              break
            }
          }
        } catch {
          // ignore
        }
      }
      const fromAgent = normalizeSessionId(matchedAgent?.session?.header?.parentSession)
      if (fromAgent) {
        recordParentSession(ctx, currentId, fromAgent)
        return fromAgent
      }
    }

    const sessions = getContextService<SessionsServiceLike>(ctx, 'sessions')
    if (sessions) {
      let matchedSession: DshSessionLike | undefined
      try {
        matchedSession = sessions.get?.(currentId)
      } catch {
        // fallback to list
      }
      if (!matchedSession && sessions.list) {
        try {
          for (const candidate of sessions.list()) {
            if (normalizeSessionId(candidate?.id) === currentId) {
              matchedSession = candidate
              break
            }
          }
        } catch {
          // ignore
        }
      }
      const fromSession = normalizeSessionId(matchedSession?.header?.parentSession)
      if (fromSession) {
        recordParentSession(ctx, currentId, fromSession)
        return fromSession
      }
    }

    const cached = trackedParentsByContext.get(ctx)?.get(currentId)
    if (cached) return cached
  }

  return undefined
}

/**
 * Walk `sessionId -> parentSession -> ...` with cycle protection and a depth cap
 * (default max 8 ancestor hops).
 */
export function resolveSessionLineage(
  ctx: MeshContextLike | undefined,
  sessionId: string,
  options?: {
    maxDepth?: number
    agent?: DshAgentLike
  },
): string[] {
  const startId = normalizeSessionId(sessionId)
  if (!startId) return []

  const maxDepth = Math.max(0, options?.maxDepth ?? MAX_PARENT_SESSION_DEPTH)
  const result: string[] = [startId]
  const visited = new Set<string>([startId])

  let current = startId
  for (let depth = 0; depth < maxDepth; depth++) {
    const parent = resolveParentSessionId(ctx, current, depth === 0 ? options?.agent : undefined)
    if (!parent || visited.has(parent)) break
    visited.add(parent)
    result.push(parent)
    current = parent
  }

  return result
}
