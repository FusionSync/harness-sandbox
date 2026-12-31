import type {
  ControlPlaneAdapter,
  ControlPlanePathPrefix,
  DeviceEntry,
  IceServer,
  MeshAccountProvider,
  MeshLogger,
  RelayService,
} from '../../../harness-shared/src/index'

export type MeshPathKind =
  | 'lan_tcp'
  | 'webrtc_direct'
  | 'webrtc_turn'
  | 'circuit_relay'
  | 'signaling_relay'
  | 'unknown'

export type MeshConnectionState = 'disconnected' | 'connecting' | 'connected' | 'waking'

export interface MeshDeviceView {
  readonly terminalId: string
  readonly deviceNetId: string
  readonly kind: string
  readonly displayName: string
  readonly hostname: string
  readonly isLocal: boolean
  readonly online: boolean
  readonly presence: DeviceEntry['presence']
  readonly allowRemoteAccess: boolean
  readonly connection: MeshConnectionState
  readonly pathKind?: MeshPathKind
  readonly rttMs?: number | null
  readonly endpoints: readonly string[]
}

export interface MeshDirectorySnapshot {
  readonly localTerminalId: string
  readonly localDeviceNetId: string
  readonly localDisplayName: string
  readonly allowRemoteAccess: boolean
  readonly controlPlaneUrl: string
  readonly connectedSignaling: boolean
  readonly configVersion: number
  readonly devices: readonly MeshDeviceView[]
}

export interface MeshConnectResult {
  readonly deviceNetId: string
  readonly terminalId: string
  readonly state: MeshConnectionState
  readonly waking?: boolean
  readonly retryAfterMs?: number
  readonly pathKind?: MeshPathKind
  readonly rttMs?: number | null
}

export interface MeshSignalEnvelope {
  readonly from?: { readonly tenantId?: string; readonly userId?: string; readonly nodeId?: string } | string
  readonly to?: { readonly tenantId?: string; readonly userId?: string; readonly nodeId?: string } | string
  readonly from_terminal_id?: string
  readonly to_terminal_id?: string
  readonly targetBootId?: string
  readonly kind: string
  readonly payload: unknown
  readonly sentAt?: string
}

export interface MeshChannelLike {
  readonly id?: string
  readonly deviceId?: string
  readonly closed?: Promise<void>
  read(): Promise<Uint8Array | null>
  write(data: Uint8Array): Promise<void>
  close(): Promise<void>
  abort(error?: Error): void
}

export interface MeshChannelContextLike {
  readonly peer: { readonly id: string }
}

export type MeshChannelHandler = (channel: MeshChannelLike, context: MeshChannelContextLike) => void | Promise<void>

export interface HarnessDeviceNetConfig {
  readonly controlPlane?: ControlPlaneAdapter
  readonly account?: MeshAccountProvider
  readonly pathPrefix?: ControlPlanePathPrefix
  readonly stateDir?: string
  readonly terminalId?: string
  readonly instanceId?: string
  readonly kind?: 'desktop' | 'byo_server' | 'cloud_sandbox' | 'agent_sandbox'
  readonly displayName?: string
  readonly hostname?: string
  readonly capabilities?: readonly string[]
  readonly endpoints?: readonly string[]
  readonly enableP2P?: boolean
  readonly heartbeatIntervalSeconds?: number
  readonly logger?: MeshLogger
  readonly iceServers?: readonly IceServer[]
  readonly relayServices?: readonly RelayService[]
}
