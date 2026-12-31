/**
 * HeadlessRuntimeTracker — tracks in-flight turns, active terminals (with B1 fix),
 * draining state, and live streams for `GET /internal/control/runtime-state`.
 */

import {
  getContextService,
  type DshAgentLike,
  type MeshContextLike,
  type RuntimeState,
} from '../../../harness-shared/src/index'
import type { HeadlessSessionStore } from './session-store'

export interface RuntimeStateSnapshot extends RuntimeState {
  readonly ok: true
  readonly activeSessionIds: string[]
  readonly activeSessions: number
  readonly bootstrappedSessions: number
  readonly uptimeMs: number
  readonly lastActiveAt: number
}

export class HeadlessRuntimeTracker {
  private readonly activeByStatus = new Set<string>()
  private readonly activeByTurnEvent = new Set<string>()
  private readonly startedAt = Date.now()
  private lastActiveAt = Date.now()
  private draining = false
  private disposers: Array<() => void> = []
  private readonly getLiveStreams?: () => number

  constructor(
    private readonly ctx: MeshContextLike,
    private readonly store: HeadlessSessionStore,
    options?: { getLiveStreams?: () => number },
  ) {
    this.getLiveStreams = options?.getLiveStreams
  }

  get isDraining(): boolean {
    return this.draining
  }

  markDraining(value = true): void {
    this.draining = value
  }

  touchActivity(): void {
    this.lastActiveAt = Date.now()
  }

  bind(): () => void {
    const agents = getContextService<{ list?(): Iterable<DshAgentLike> }>(this.ctx, 'agents')
    if (agents?.list) {
      try {
        for (const agent of agents.list()) {
          if (agent?.status === 'running') {
            const sid = String(agent.session?.id ?? agent.id ?? '')
            if (sid) this.activeByStatus.add(sid)
          }
        }
      } catch {
        // ignore
      }
    }

    const offStatus = this.ctx.on?.(
      'agent/status',
      (payload: { agent?: DshAgentLike; status?: string }) => {
        const sid = String(payload?.agent?.session?.id ?? payload?.agent?.id ?? '')
        if (!sid) return
        if (payload?.status === 'running') {
          this.activeByStatus.add(sid)
        } else {
          this.activeByStatus.delete(sid)
        }
        this.lastActiveAt = Date.now()
      },
      { global: true },
    )
    if (offStatus) this.disposers.push(offStatus)

    const offAgentDisposed = this.ctx.on?.(
      'agent/disposed',
      (payload: { agent?: DshAgentLike }) => {
        const sid = String(payload?.agent?.session?.id ?? payload?.agent?.id ?? '')
        if (!sid) return
        this.activeByStatus.delete(sid)
        this.activeByTurnEvent.delete(sid)
      },
      { global: true },
    )
    if (offAgentDisposed) this.disposers.push(offAgentDisposed)

    const offSessionEvent = this.ctx.on?.(
      'session/event',
      (session: { id?: unknown }, event: { type?: unknown }) => {
        const sid = String(session?.id ?? '')
        if (!sid) return
        if (event?.type === 'turn/start') {
          this.activeByTurnEvent.add(sid)
          this.lastActiveAt = Date.now()
        } else if (event?.type === 'turn/end') {
          this.activeByTurnEvent.delete(sid)
          this.lastActiveAt = Date.now()
        }
      },
      { global: true },
    )
    if (offSessionEvent) this.disposers.push(offSessionEvent)

    const offSessionDisposed = this.ctx.on?.(
      'session/disposed',
      (session: { id?: unknown }) => {
        const sid = String(session?.id ?? '')
        if (!sid) return
        this.activeByStatus.delete(sid)
        this.activeByTurnEvent.delete(sid)
      },
      { global: true },
    )
    if (offSessionDisposed) this.disposers.push(offSessionDisposed)

    return () => {
      for (const dispose of this.disposers.splice(0)) {
        try {
          dispose()
        } catch {
          // ignore
        }
      }
      this.activeByStatus.clear()
      this.activeByTurnEvent.clear()
    }
  }

  /**
   * B1 Fix: DSH `TerminalController.list(sessionId)` is session-scoped.
   * Sum running terminals across every known session ID (active, bootstrapped, live agents,
   * live sessions, and `terminalController.owners`) so long-running terminal tasks are never
   * misclassified as idle.
   */
  private countActiveTerminals(activeSessionIds: Iterable<string>): number {
    try {
      const term = getContextService<{
        list?(sessionId: string): Array<{ state?: unknown }> | unknown
        count?(): number
        owners?: Map<string, unknown>
      }>(this.ctx, 'terminalController')
      if (!term) return 0
      if (typeof term.count === 'function') return term.count()
      if (typeof term.list !== 'function') return 0

      const sessionIds = new Set<string>(activeSessionIds)
      for (const record of this.store.list()) {
        sessionIds.add(record.sessionId)
      }
      const agents = getContextService<{ list?(): Iterable<DshAgentLike> }>(this.ctx, 'agents')
      if (agents?.list) {
        try {
          for (const agent of agents.list()) {
            const sid = String(agent?.session?.id ?? agent?.id ?? '')
            if (sid) sessionIds.add(sid)
          }
        } catch {
          // ignore
        }
      }
      const sessions = getContextService<{ list?(): Iterable<{ id?: unknown }> }>(this.ctx, 'sessions')
      if (sessions?.list) {
        try {
          for (const session of sessions.list()) {
            const sid = String(session?.id ?? '')
            if (sid) sessionIds.add(sid)
          }
        } catch {
          // ignore
        }
      }
      if (term.owners instanceof Map) {
        for (const key of term.owners.keys()) {
          if (typeof key === 'string' && key) sessionIds.add(key)
        }
      }

      let total = 0
      for (const sid of sessionIds) {
        let listed: unknown
        try {
          listed = term.list(sid)
        } catch {
          continue
        }
        if (!Array.isArray(listed)) continue
        for (const info of listed) {
          const state = (info as { state?: unknown } | null)?.state
          if (state === undefined || state === 'running') total += 1
        }
      }
      return total
    } catch {
      return 0
    }
  }

  private countLiveStreams(): number {
    if (typeof this.getLiveStreams === 'function') {
      try {
        return Math.max(0, Math.floor(this.getLiveStreams()))
      } catch {
        return 0
      }
    }
    const gk = getContextService<{ getLiveStreamCount?(): number }>(this.ctx, 'harnessGatekeeper')
    if (gk && typeof gk.getLiveStreamCount === 'function') {
      try {
        return Math.max(0, Math.floor(gk.getLiveStreamCount()))
      } catch {
        return 0
      }
    }
    return 0
  }

  snapshot(): RuntimeStateSnapshot {
    const activeSet = new Set<string>([...this.activeByStatus, ...this.activeByTurnEvent])

    const agents = getContextService<{ list?(): Iterable<DshAgentLike> }>(this.ctx, 'agents')
    if (agents?.list) {
      try {
        for (const agent of agents.list()) {
          const sid = String(agent?.session?.id ?? agent?.id ?? '')
          if (sid && agent.status === 'running') {
            activeSet.add(sid)
          }
        }
      } catch {
        // ignore
      }
    }

    const activeSessionIds = [...activeSet]
    return {
      ok: true,
      activeTurns: activeSessionIds.length,
      activeTerminals: this.countActiveTerminals(activeSessionIds),
      draining: this.draining,
      liveStreams: this.countLiveStreams(),
      activeSessionIds,
      activeSessions: activeSessionIds.length,
      bootstrappedSessions: this.store.size,
      uptimeMs: Math.max(0, Date.now() - this.startedAt),
      lastActiveAt: this.lastActiveAt,
    }
  }
}
