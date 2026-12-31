import type { CallerContext } from './gatekeeper-types'

const DEFAULT_MAX_ENTRIES = 4096

class BoundedMap<K, V> {
  private readonly map = new Map<K, V>()

  constructor(private readonly maxEntries = DEFAULT_MAX_ENTRIES) {}

  get size(): number {
    return this.map.size
  }

  has(key: K): boolean {
    return this.map.has(key)
  }

  get(key: K): V | undefined {
    return this.map.get(key)
  }

  set(key: K, value: V): void {
    if (this.map.has(key)) this.map.delete(key)
    this.map.set(key, value)
    while (this.map.size > this.maxEntries) {
      const oldest = this.map.keys().next()
      if (oldest.done) break
      this.map.delete(oldest.value)
    }
  }

  delete(key: K): boolean {
    return this.map.delete(key)
  }

  clear(): void {
    this.map.clear()
  }
}

export interface PendingRemoteEvent {
  readonly eventId: string
  readonly clientId?: string
  readonly sessionId?: string
  readonly deliveredAt: number
}

export class CallerScope {
  readonly principal: string
  private readonly sessions = new BoundedMap<string, string | undefined>()
  private readonly workspaces = new BoundedMap<string, string | undefined>()
  private readonly events = new BoundedMap<string, PendingRemoteEvent>()
  private readonly clients = new BoundedMap<string, number>(256)

  constructor(principal: string) {
    this.principal = principal
  }

  markSessionVerified(sessionId: string, cwd?: string): void {
    if (!sessionId) return
    const existing = this.sessions.get(sessionId)
    this.sessions.set(sessionId, cwd ?? existing)
  }

  isSessionVerified(sessionId: string): boolean {
    return this.sessions.has(sessionId)
  }

  sessionCwd(sessionId: string): string | undefined {
    return this.sessions.get(sessionId)
  }

  markWorkspaceVerified(workspaceId: string, workspacePath?: string): void {
    if (!workspaceId) return
    const existing = this.workspaces.get(workspaceId)
    this.workspaces.set(workspaceId, workspacePath ?? existing)
  }

  isWorkspaceVerified(workspaceId: string): boolean {
    return this.workspaces.has(workspaceId)
  }

  workspacePath(workspaceId: string): string | undefined {
    return this.workspaces.get(workspaceId)
  }

  registerEventClient(clientId: string): void {
    if (clientId) this.clients.set(clientId, Date.now())
  }

  hasEventClient(clientId: string): boolean {
    return this.clients.has(clientId)
  }

  recordPendingEvent(event: Omit<PendingRemoteEvent, 'deliveredAt'>): void {
    if (!event.eventId) return
    this.events.set(event.eventId, { ...event, deliveredAt: Date.now() })
  }

  getPendingEvent(eventId: string): PendingRemoteEvent | undefined {
    return this.events.get(eventId)
  }

  settlePendingEvent(eventId: string): boolean {
    return this.events.delete(eventId)
  }

  get pendingEventCount(): number {
    return this.events.size
  }
}

export function callerPrincipalKey(caller: CallerContext): string {
  return `${caller.transport}|${caller.role}|${caller.userId}|${caller.peerId}`
}

export class GatekeeperScopeRegistry {
  private readonly scopes = new BoundedMap<string, CallerScope>(1024)

  forCaller(caller: CallerContext): CallerScope {
    const key = callerPrincipalKey(caller)
    let scope = this.scopes.get(key)
    if (!scope) {
      scope = new CallerScope(key)
      this.scopes.set(key, scope)
    }
    return scope
  }

  clear(): void {
    this.scopes.clear()
  }
}

export const defaultGatekeeperScopeRegistry = new GatekeeperScopeRegistry()
