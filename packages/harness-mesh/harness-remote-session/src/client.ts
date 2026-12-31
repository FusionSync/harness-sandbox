/**
 * harness-remote-session/client — Browser-side remote workspace & session service.
 */

import { type MeshContextLike } from '../../harness-shared/src/client'
import {
  HarnessRemoteSessionRpc,
  decodeRemoteWorkspaceId,
  encodeRemoteSessionId,
  encodeRemoteWorkspaceId,
  type RemoteConnectedDeviceInfo,
  type RemoteDiscoverySnapshot,
  type RemoteSessionSummary,
  type RemoteWorkspaceCreatedResult,
  type RemoteWorkspaceEntry,
} from './shared/rpc'

export {
  HarnessRemoteSessionRpc,
  decodeRemoteWorkspaceId,
  encodeRemoteSessionId,
  encodeRemoteWorkspaceId,
  type RemoteConnectedDeviceInfo,
  type RemoteDiscoverySnapshot,
  type RemoteSessionSummary,
  type RemoteWorkspaceCreatedResult,
  type RemoteWorkspaceEntry,
}

export interface HarnessRemoteSessionClientService {
  getConnectedDevices(): readonly RemoteConnectedDeviceInfo[]
  hasConnectedRemoteDevices(): boolean
  getDeviceLabel(deviceNetId: string): string | undefined
  getWorkspacePath(workspaceId: string): string | undefined
  getWorkspaces(): readonly RemoteWorkspaceEntry[]
  refresh(): Promise<RemoteDiscoverySnapshot>
  subscribeRemoteWorkspaces(listener: () => void): () => void
  createRemoteWorkspace(deviceNetId: string, path: string): Promise<RemoteWorkspaceCreatedResult>
  startSessionInRemoteWorkspace(workspaceId: string): Promise<RemoteSessionSummary>
}

export function createRemoteSessionClientService(ctx: MeshContextLike): HarnessRemoteSessionClientService {
  let snapshot: RemoteDiscoverySnapshot = { devices: [], workspaces: [], sessions: [] }
  const listeners = new Set<() => void>()

  const notify = () => {
    for (const listener of [...listeners]) {
      try {
        listener()
      } catch {
        // ignore
      }
    }
  }

  const rpc = ctx.connection?.rpc ? HarnessRemoteSessionRpc.client(ctx) : null

  return {
    getConnectedDevices: () => snapshot.devices,
    hasConnectedRemoteDevices: () => snapshot.devices.length > 0,
    getDeviceLabel: (deviceNetId) =>
      snapshot.devices.find((d) => d.deviceNetId === deviceNetId)?.displayName,
    getWorkspacePath: (workspaceId) =>
      snapshot.workspaces.find((w) => w.workspaceId === workspaceId)?.path,
    getWorkspaces: () => snapshot.workspaces,
    async refresh() {
      if (!rpc) return snapshot
      snapshot = await rpc.invoke('getDiscoverySnapshot')
      notify()
      return snapshot
    },
    subscribeRemoteWorkspaces(listener) {
      listeners.add(listener)
      return () => {
        listeners.delete(listener)
      }
    },
    async createRemoteWorkspace(deviceNetId, targetPath) {
      if (!rpc) throw new Error('harness-remote-session: connection RPC unavailable')
      const created = await rpc.invoke('createWorkspace', deviceNetId, targetPath)
      snapshot = await rpc.invoke('getDiscoverySnapshot')
      notify()
      return created
    },
    async startSessionInRemoteWorkspace(workspaceId) {
      if (!rpc) throw new Error('harness-remote-session: connection RPC unavailable')
      const parsed = decodeRemoteWorkspaceId(workspaceId)
      if (!parsed) throw new Error(`Invalid remote workspaceId: ${workspaceId}`)
      const wsPath = snapshot.workspaces.find((w) => w.workspaceId === workspaceId)?.path
      const session = await rpc.invoke('createSession', parsed.deviceNetId, {
        workspaceId: parsed.workspaceId,
        ...(wsPath ? { cwd: wsPath } : {}),
      })
      snapshot = await rpc.invoke('getDiscoverySnapshot')
      notify()
      return session
    },
  }
}

export const name = 'harness-remote-session'
export const provide = 'harnessRemoteSession'

export function apply(ctx: MeshContextLike) {
  const service = createRemoteSessionClientService(ctx)
  const offProvide = ctx.provide?.('harnessRemoteSession', service)
  void service.refresh().catch(() => undefined)
  return () => {
    if (typeof offProvide === 'function') offProvide()
  }
}
