import type {
  DshConnectionLike,
  DshUpgradeRoute,
  DshWebRoute,
  DshWebServerLike,
  MeshLogger,
} from '../../../harness-shared/src/index'

export { NOOP_LOGGER } from '../../../harness-shared/src/index'
export type {
  DshConnectionLike as GatekeeperConnectionLike,
  DshUpgradeRoute as GatekeeperUpgradeRoute,
  DshWebRoute as GatekeeperWebRoute,
  DshWebServerLike as GatekeeperWebServerLike,
  MeshLogger as GatekeeperLogger,
}

export type GatekeeperRole = 'owner' | 'app_locked' | 'guest' | 'supervisor'

export type GatekeeperTransportKind = 'devicenet-v2' | 'direct-http' | 'direct-uds'

export interface DNChannelLike {
  readonly id?: string
  readonly deviceId?: string
  readonly closed?: Promise<void>
  read(): Promise<Uint8Array | null>
  write(data: Uint8Array): Promise<void>
  close(): Promise<void>
  abort(error?: Error): void
}

export interface DNChannelContextLike {
  readonly peer: { readonly id: string }
}

export type DNChannelHandlerLike = (channel: DNChannelLike, context: DNChannelContextLike) => void | Promise<void>

export interface DNChannelOptionsLike {
  readonly timeoutMs?: number
}

export type DisposeFn = () => void

export interface CallerContext {
  readonly role: GatekeeperRole
  readonly peerId: string
  readonly userId: string
  readonly transport: GatekeeperTransportKind
  readonly allowedRoots?: readonly string[]
  readonly allowedWorkspaces?: readonly string[]
  readonly allowedSessionIds?: readonly string[]
  readonly allowTerminal: boolean
  readonly unjailed?: boolean
  readonly allowConfigSync?: boolean
}

export interface LocalDshTarget {
  readonly origin: string
  readonly protocol: 'http:' | 'https:'
  readonly hostname: string
  readonly port: number
  readonly hostHeader: string
  readonly cookie?: string
}

export interface GatekeeperNetworkDirectoryDevice {
  readonly deviceNetId: string
  readonly isLocal: boolean
  readonly connection: string
  readonly allowRemoteAccess: boolean
}

export interface GatekeeperNetworkDirectorySnapshot {
  readonly devices: readonly GatekeeperNetworkDirectoryDevice[]
}

export interface GatekeeperNetworkLike {
  whenReady(): Promise<void>
  openChannel(deviceNetId: string, protocol: string, options?: DNChannelOptionsLike): Promise<DNChannelLike>
  handle(protocol: string, handler: DNChannelHandlerLike): DisposeFn
  assertInboundAllowed(peerDeviceNetId: string): void
  onInboundRevoked(listener: (peerDeviceNetId?: string) => void): DisposeFn
  subscribeDirectory?(listener: (event?: Record<string, unknown>) => void): DisposeFn
  getDirectorySnapshot?(): GatekeeperNetworkDirectorySnapshot
}

export interface GatekeeperConfig {
  readonly localDshBaseUrl?: string
  readonly localDshCookie?: string
  readonly localDshLaunchToken?: string
  readonly resolveLocalDshTarget?: () => Promise<LocalDshTarget> | LocalDshTarget
  readonly directToken?: string
  readonly supervisorToken?: string
  readonly internalToken?: string
  readonly socketPath?: string
  readonly mode?: 'cloud_host' | 'autonomous_agent' | 'standalone_pair' | string
  readonly directOwnerToken?: string
  readonly directScopeSigningKey?: string
  readonly directAllowedRoots?: readonly string[]
  readonly directUnjailed?: boolean
  readonly directAllowTerminal?: boolean
  readonly directAllowConfigSync?: boolean
  readonly listenPort?: number
  readonly listenHost?: string
  /** Preferred protocol identifier (default: `harness.dsh.v2`). */
  readonly protocol?: string
  /** Optional compatibility protocol aliases registered alongside the primary protocol. */
  readonly protocolAliases?: readonly string[]
  /** Optional extra path prefixes permitted exclusively on the UDS supervisor channel. */
  readonly extraSupervisorPrefixes?: readonly string[]
  readonly resolveDeviceNetCaller?: (peerDeviceNetId: string) => Promise<CallerContext> | CallerContext
  readonly isAdmissionPaused?: () => boolean
  readonly isSessionLocked?: (sessionId: string) => boolean
  readonly graceTtlMs?: number
  readonly ringBufferBytes?: number
  readonly acquireTimeoutMs?: number
  readonly wsMaxOutboundQueueBytes?: number
  readonly logger?: MeshLogger
}
