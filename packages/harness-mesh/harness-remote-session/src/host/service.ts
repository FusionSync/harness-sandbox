/**
 * HarnessRemoteSessionHost — cross-device remote workspace & session aggregator
 * speaking natively over `harness-gatekeeper` v2 (`V2PeerClientPool`) and atomically
 * evicting all cached remote workspaces/sessions when a peer disconnects or is revoked.
 */

import path from 'node:path'
import type { HarnessDeviceNetService } from '../../../harness-devicenet/src/host/service'
import type { HarnessGatekeeperService } from '../../../harness-gatekeeper/src/index'
import { NOOP_LOGGER, type MeshLogger } from '../../../harness-shared/src/index'
import {
  encodeRemoteSessionId,
  encodeRemoteWorkspaceId,
  type RemoteConnectedDeviceInfo,
  type RemoteDiscoverySnapshot,
  type RemoteSessionSummary,
  type RemoteWorkspaceCreatedResult,
  type RemoteWorkspaceEntry,
} from '../shared/rpc'

export class HarnessRemoteSessionHost {
  private readonly network: HarnessDeviceNetService
  private readonly getGatekeeper: () => HarnessGatekeeperService | undefined
  private readonly logger: MeshLogger

  private readonly peerWorkspaces = new Map<string, RemoteWorkspaceEntry[]>()
  private readonly peerSessions = new Map<string, RemoteSessionSummary[]>()
  private readonly listeners = new Set<() => void>()
  private readonly disposers: Array<() => void> = []

  constructor(options: {
    network: HarnessDeviceNetService
    getGatekeeper?: () => HarnessGatekeeperService | undefined
    logger?: MeshLogger
  }) {
    this.network = options.network
    this.getGatekeeper = options.getGatekeeper ?? (() => undefined)
    this.logger = options.logger ?? NOOP_LOGGER

    this.disposers.push(
      this.network.subscribeDirectory(() => this.syncConnectedPeers()),
      this.network.onInboundRevoked((peerId) => {
        if (peerId) {
          this.evictPeer(peerId)
        } else {
          this.evictAll()
        }
      }),
    )
  }

  subscribe(listener: () => void): () => void {
    this.listeners.add(listener)
    return () => {
      this.listeners.delete(listener)
    }
  }

  getConnectedDevices(): RemoteConnectedDeviceInfo[] {
    const snap = this.network.getDirectorySnapshot()
    return snap.devices
      .filter((d) => !d.isLocal && d.connection === 'connected' && d.allowRemoteAccess)
      .map((d) => ({
        deviceNetId: d.deviceNetId,
        terminalId: d.terminalId,
        displayName: d.displayName || d.hostname || d.deviceNetId,
        hostname: d.hostname,
      }))
  }

  getDiscoverySnapshot(): RemoteDiscoverySnapshot {
    const devices = this.getConnectedDevices()
    const allowed = new Set(devices.map((d) => d.deviceNetId))
    const workspaces: RemoteWorkspaceEntry[] = []
    const sessions: RemoteSessionSummary[] = []

    for (const [envId, list] of this.peerWorkspaces) {
      if (allowed.has(envId)) workspaces.push(...list)
    }
    for (const [envId, list] of this.peerSessions) {
      if (allowed.has(envId)) sessions.push(...list)
    }
    return { devices, workspaces, sessions }
  }

  /**
   * Refreshes remote workspaces and sessions from `deviceNetId` over native v2 HTTP `/api/*`.
   */
  async refreshPeer(deviceNetId: string): Promise<RemoteDiscoverySnapshot> {
    const gk = this.getGatekeeper()
    if (!gk) {
      return this.getDiscoverySnapshot()
    }
    const dev = this.getConnectedDevices().find((d) => d.deviceNetId === deviceNetId)
    const deviceLabel = dev?.displayName ?? deviceNetId

    try {
      const client = await gk.peerPool.acquire(deviceNetId)
      const [wsRes, sessRes] = await Promise.all([
        client.request({
          method: 'POST',
          path: '/api/workspace/list',
          headers: { 'content-type': 'application/json' },
          body: JSON.stringify({}),
        }),
        client.request({
          method: 'POST',
          path: '/api/session/list',
          headers: { 'content-type': 'application/json' },
          body: JSON.stringify({}),
        }),
      ])

      if (wsRes.status >= 200 && wsRes.status < 300) {
        const parsed = wsRes.json<{ workspaces?: Array<Record<string, unknown>> } | Array<Record<string, unknown>>>()
        const rawList = Array.isArray(parsed) ? parsed : (Array.isArray(parsed?.workspaces) ? parsed.workspaces : [])
        const mapped: RemoteWorkspaceEntry[] = rawList
          .filter((w) => typeof w.workspaceId === 'string' || typeof w.id === 'string')
          .map((w) => {
            const rawId = String(w.workspaceId ?? w.id)
            const wsPath = typeof w.path === 'string' ? w.path : ''
            const name = typeof w.name === 'string' && w.name.trim()
              ? w.name.trim()
              : (wsPath ? path.posix.basename(wsPath.replace(/\\/g, '/')) : rawId)
            const sessionIds = Array.isArray(w.sessionIds)
              ? w.sessionIds.filter((s): s is string => typeof s === 'string').map((s) => encodeRemoteSessionId(deviceNetId, s))
              : []
            return {
              workspaceId: encodeRemoteWorkspaceId(deviceNetId, rawId),
              rawWorkspaceId: rawId,
              deviceNetId,
              deviceLabel,
              name,
              path: wsPath,
              sessionIds,
            }
          })
        this.peerWorkspaces.set(deviceNetId, mapped)
      }

      if (sessRes.status >= 200 && sessRes.status < 300) {
        const parsed = sessRes.json<{ sessions?: Array<Record<string, unknown>> } | Array<Record<string, unknown>>>()
        const rawList = Array.isArray(parsed) ? parsed : (Array.isArray(parsed?.sessions) ? parsed.sessions : [])
        const mapped: RemoteSessionSummary[] = rawList
          .filter((s) => typeof s.sessionId === 'string' || typeof s.id === 'string')
          .map((s) => {
            const rawId = String(s.sessionId ?? s.id)
            return {
              sessionId: encodeRemoteSessionId(deviceNetId, rawId),
              rawSessionId: rawId,
              deviceNetId,
              ...(typeof s.workspaceId === 'string'
                ? { workspaceId: encodeRemoteWorkspaceId(deviceNetId, s.workspaceId) }
                : {}),
              ...(typeof s.title === 'string' ? { title: s.title } : {}),
              ...(typeof s.cwd === 'string' ? { cwd: s.cwd } : {}),
              ...(typeof s.updatedAt === 'number' ? { updatedAt: s.updatedAt } : {}),
            }
          })
        this.peerSessions.set(deviceNetId, mapped)
      }

      this.notify()
    } catch (err) {
      this.logger.warn('harness-remote-session: failed to refresh peer', {
        deviceNetId,
        error: err instanceof Error ? err.message : String(err),
      })
    }

    return this.getDiscoverySnapshot()
  }

  async createWorkspace(deviceNetId: string, targetPath: string): Promise<RemoteWorkspaceCreatedResult> {
    const gk = this.getGatekeeper()
    if (!gk) throw new Error('harness-remote-session: harnessGatekeeper is unavailable')
    const client = await gk.peerPool.acquire(deviceNetId)
    const res = await client.request({
      method: 'POST',
      path: '/api/workspace/create',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ path: targetPath }),
    })
    if (res.status < 200 || res.status >= 300) {
      throw new Error(`Remote workspace/create failed with HTTP ${res.status}: ${res.text()}`)
    }
    const data = res.json<Record<string, unknown>>()
    const rawWorkspaceId = String(data.workspaceId ?? data.id ?? `ws-${Date.now()}`)
    const wsPath = typeof data.path === 'string' ? data.path : targetPath
    const name = typeof data.name === 'string' && data.name.trim()
      ? data.name.trim()
      : path.posix.basename(wsPath.replace(/\\/g, '/')) || wsPath

    const dev = this.getConnectedDevices().find((d) => d.deviceNetId === deviceNetId)
    const created: RemoteWorkspaceCreatedResult = {
      workspaceId: encodeRemoteWorkspaceId(deviceNetId, rawWorkspaceId),
      rawWorkspaceId,
      deviceNetId,
      path: wsPath,
      name,
    }
    const existing = this.peerWorkspaces.get(deviceNetId) ?? []
    this.peerWorkspaces.set(deviceNetId, [
      ...existing.filter((w) => w.rawWorkspaceId !== rawWorkspaceId),
      {
        workspaceId: created.workspaceId,
        rawWorkspaceId,
        deviceNetId,
        deviceLabel: dev?.displayName ?? deviceNetId,
        name,
        path: wsPath,
        sessionIds: [],
      },
    ])
    this.notify()
    return created
  }

  async createSession(
    deviceNetId: string,
    params: { cwd?: string; workspaceId?: string; title?: string },
  ): Promise<RemoteSessionSummary> {
    const gk = this.getGatekeeper()
    if (!gk) throw new Error('harness-remote-session: harnessGatekeeper is unavailable')
    const client = await gk.peerPool.acquire(deviceNetId)
    const res = await client.request({
      method: 'POST',
      path: '/api/session/create',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify(params),
    })
    if (res.status < 200 || res.status >= 300) {
      throw new Error(`Remote session/create failed with HTTP ${res.status}: ${res.text()}`)
    }
    const data = res.json<Record<string, unknown>>()
    const rawSessionId = String(data.sessionId ?? data.id ?? `sess-${Date.now()}`)
    const summary: RemoteSessionSummary = {
      sessionId: encodeRemoteSessionId(deviceNetId, rawSessionId),
      rawSessionId,
      deviceNetId,
      ...(params.workspaceId ? { workspaceId: params.workspaceId } : {}),
      ...(typeof data.title === 'string' ? { title: data.title } : (params.title ? { title: params.title } : {})),
      ...(typeof data.cwd === 'string' ? { cwd: data.cwd } : (params.cwd ? { cwd: params.cwd } : {})),
      updatedAt: Date.now(),
    }
    const existing = this.peerSessions.get(deviceNetId) ?? []
    this.peerSessions.set(deviceNetId, [...existing, summary])
    this.notify()
    return summary
  }

  async promptSession(deviceNetId: string, rawSessionId: string, text: string): Promise<{ ok: boolean }> {
    const gk = this.getGatekeeper()
    if (!gk) throw new Error('harness-remote-session: harnessGatekeeper is unavailable')
    const client = await gk.peerPool.acquire(deviceNetId)
    const res = await client.request({
      method: 'POST',
      path: '/api/session/prompt',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ sessionId: rawSessionId, prompt: text }),
    })
    if (res.status < 200 || res.status >= 300) {
      throw new Error(`Remote session/prompt failed with HTTP ${res.status}`)
    }
    return { ok: true }
  }

  async cancelSession(deviceNetId: string, rawSessionId: string): Promise<{ ok: boolean }> {
    const gk = this.getGatekeeper()
    if (!gk) throw new Error('harness-remote-session: harnessGatekeeper is unavailable')
    const client = await gk.peerPool.acquire(deviceNetId)
    const res = await client.request({
      method: 'POST',
      path: '/api/session/cancel',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ sessionId: rawSessionId }),
    })
    if (res.status < 200 || res.status >= 300) {
      throw new Error(`Remote session/cancel failed with HTTP ${res.status}`)
    }
    return { ok: true }
  }

  /**
   * Atomic eviction: removes all remote workspaces and sessions belonging to `deviceNetId`
   * and closes its pooled v2 transport session (`GoAway`).
   */
  evictPeer(deviceNetId: string): { evicted: boolean } {
    const hadWs = this.peerWorkspaces.delete(deviceNetId)
    const hadSess = this.peerSessions.delete(deviceNetId)
    const gk = this.getGatekeeper()
    if (gk) {
      void gk.peerPool.evictPeer(deviceNetId, 'remote_session_evicted').catch(() => {})
    }
    if (hadWs || hadSess) {
      this.notify()
    }
    return { evicted: hadWs || hadSess }
  }

  evictAll(): void {
    const hadAny = this.peerWorkspaces.size > 0 || this.peerSessions.size > 0
    this.peerWorkspaces.clear()
    this.peerSessions.clear()
    if (hadAny) this.notify()
  }

  dispose(): void {
    for (const d of this.disposers.splice(0)) {
      try {
        d()
      } catch {
        // ignore
      }
    }
    this.evictAll()
    this.listeners.clear()
  }

  private syncConnectedPeers(): void {
    const connected = new Set(this.getConnectedDevices().map((d) => d.deviceNetId))
    let changed = false
    for (const envId of [...this.peerWorkspaces.keys()]) {
      if (!connected.has(envId)) {
        this.peerWorkspaces.delete(envId)
        this.peerSessions.delete(envId)
        changed = true
      }
    }
    if (changed) this.notify()
  }

  private notify(): void {
    for (const listener of [...this.listeners]) {
      try {
        listener()
      } catch {
        // ignore
      }
    }
  }
}
