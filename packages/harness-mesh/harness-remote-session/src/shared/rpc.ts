import { ConnectionRpcProtocol } from '../../../harness-shared/src/client'

export const REMOTE_WORKSPACE_ID_PREFIX = 'aw~'
export const REMOTE_SESSION_ID_PREFIX = 'ac~'

export function encodeRemoteWorkspaceId(deviceNetId: string, workspaceId: string): string {
  return `${REMOTE_WORKSPACE_ID_PREFIX}${deviceNetId}~${workspaceId}`
}

export function decodeRemoteWorkspaceId(value: string): { deviceNetId: string; workspaceId: string } | undefined {
  if (!value.startsWith(REMOTE_WORKSPACE_ID_PREFIX)) return undefined
  const rest = value.slice(REMOTE_WORKSPACE_ID_PREFIX.length)
  const sep = rest.indexOf('~')
  if (sep <= 0 || sep === rest.length - 1) return undefined
  return { deviceNetId: rest.slice(0, sep), workspaceId: rest.slice(sep + 1) }
}

export function encodeRemoteSessionId(deviceNetId: string, sessionId: string): string {
  return `${REMOTE_SESSION_ID_PREFIX}${deviceNetId}~${sessionId}`
}

export function decodeRemoteSessionId(value: string): { deviceNetId: string; sessionId: string } | undefined {
  if (!value.startsWith(REMOTE_SESSION_ID_PREFIX)) return undefined
  const rest = value.slice(REMOTE_SESSION_ID_PREFIX.length)
  const sep = rest.indexOf('~')
  if (sep <= 0 || sep === rest.length - 1) return undefined
  return { deviceNetId: rest.slice(0, sep), sessionId: rest.slice(sep + 1) }
}

export interface RemoteConnectedDeviceInfo {
  readonly deviceNetId: string
  readonly terminalId: string
  readonly displayName: string
  readonly hostname?: string
}

export interface RemoteWorkspaceEntry {
  readonly workspaceId: string
  readonly rawWorkspaceId: string
  readonly deviceNetId: string
  readonly deviceLabel: string
  readonly name: string
  readonly path: string
  readonly sessionIds: readonly string[]
}

export interface RemoteSessionSummary {
  readonly sessionId: string
  readonly rawSessionId: string
  readonly deviceNetId: string
  readonly workspaceId?: string
  readonly title?: string
  readonly cwd?: string
  readonly updatedAt?: number
}

export interface RemoteWorkspaceCreatedResult {
  readonly workspaceId: string
  readonly rawWorkspaceId: string
  readonly deviceNetId: string
  readonly path: string
  readonly name: string
}

export interface RemoteDiscoverySnapshot {
  readonly devices: readonly RemoteConnectedDeviceInfo[]
  readonly workspaces: readonly RemoteWorkspaceEntry[]
  readonly sessions: readonly RemoteSessionSummary[]
}

export type HarnessRemoteSessionRpcSchema = {
  host: {}
  client: {
    getDiscoverySnapshot(): RemoteDiscoverySnapshot
    refreshPeer(deviceNetId: string): RemoteDiscoverySnapshot
    createWorkspace(deviceNetId: string, targetPath: string): RemoteWorkspaceCreatedResult
    createSession(deviceNetId: string, params: { cwd?: string; workspaceId?: string; title?: string }): RemoteSessionSummary
    promptSession(deviceNetId: string, sessionId: string, text: string): { ok: boolean }
    cancelSession(deviceNetId: string, sessionId: string): { ok: boolean }
    evictPeer(deviceNetId: string): { evicted: boolean }
  }
}

export const HarnessRemoteSessionRpc = new ConnectionRpcProtocol<HarnessRemoteSessionRpcSchema>('/harness-remote-session')
