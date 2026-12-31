/**
 * harness-shared — neutral L1 contracts (signatures only, no implementation).
 *
 * Source of truth: docs/architecture/08-stage2-supervisor-and-fullstack-oss-spec.md §5.8.
 * Implementations live in harness-account / harness-devicenet / harness-headless-control
 * (Stage 4A). Enterprise overlays (L2) may provide alternative implementations of the
 * same services; they must never be imported from here.
 */

// ───────────────────────────── identity / sign-in gate ─────────────────────────────

/** Normalized principal as seen by edge plugins. */
export interface MeshPrincipal {
  tenantId: string
  userId: string
  displayName?: string
  /** epoch milliseconds */
  expiresAt?: number
}

/** Service `ctx.meshAccount` (host and client each have one). Event: `mesh/account-changed`. */
export interface MeshAccountProvider {
  readonly ready: Promise<void>
  /** null = not signed in / not paired */
  current(): MeshPrincipal | null
  /** short-lived token for harness-control */
  getAccessToken(): Promise<string | null>
  /** harness-control base URL */
  controlPlaneUrl(): string
}

/** Disposer returned by effects mounted under a signed-in gate. */
export type Effect = () => void

/** Event names (neutral prefixes only). */
export const MeshEvents = {
  accountChanged: 'mesh/account-changed',
  credentialsInjected: 'harness/credentials-injected',
  sessionBootstrapped: 'harness/session-bootstrapped',
} as const

/** Service names. */
export const MeshServices = {
  account: 'meshAccount',
  controlPlane: 'meshControlPlane',
  deviceNetwork: 'meshDeviceNetwork',
  sessionContext: 'harnessSessionContext',
  gatekeeper: 'harnessGatekeeper',
} as const

/**
 * Neutral sign-in gate: mount() runs while a principal is present and its returned
 * Effect is disposed on sign-out / account switch.
 * `declare` keeps this file signature-only; the implementation ships in Stage 4A.
 */
export declare function whenSignedIn(ctx: unknown, mount: () => Effect): Effect

// ───────────────────────────── control-plane adapter ─────────────────────────────
// Wire shapes mirror pkg/sdk/meshv1 (snake_case). Field sets are frozen in Stage 3A
// against shadow-traffic fixtures; adding fields is allowed, renaming is not.

export interface ControlPlaneCredential { websocket_url: string; token: string; expires_at: string }
export interface IceServer { urls: string[]; username?: string; credential?: string }
export interface RelayService { id: string; multiaddrs: string[] }

export interface ChallengeRequest { terminal_id: string; device_net_id: string; public_key: string }
export interface ChallengeResponse { nonce: string; expires_at: string }
export interface RegisterRequest {
  terminal_id: string; device_net_id: string; public_key: string
  nonce: string; signature: string; boot_id: string
  kind?: 'desktop' | 'byo_server' | 'cloud_sandbox' | 'agent_sandbox'
  display_name?: string; hostname?: string; capabilities?: string[]; endpoints?: string[]
}
export interface RegisterResponse {
  control_plane: ControlPlaneCredential
  ice_servers: IceServer[]
  relay_urls: string[]
  relay_services: RelayService[]
  config_version: number
}
export interface DeviceEntry {
  terminal_id: string; device_net_id: string; kind: string
  display_name?: string; hostname?: string
  online: boolean; presence: 'online' | 'offline' | 'suspended' | 'waking'
  allow_remote_access: boolean; endpoints?: string[]
}
export interface SignalRequest {
  from_terminal_id: string; to_terminal_id: string; to_boot_id?: string
  kind: string; payload: unknown; signature?: string
}
export interface SignalResponse { ok: boolean; waking?: boolean; retry_after_ms?: number }
export interface TerminalReportRegister { boot_id: string; hostname?: string; platform?: string; version?: string; extra?: unknown }
export interface TerminalReportRegistered { terminal_id: string; heartbeat_interval_seconds?: number }
export interface TerminalReportHeartbeat { terminal_id: string; boot_id: string }

/** The 13 device-network methods. */
export interface DeviceNetPlatformApi {
  challenge(req: ChallengeRequest): Promise<ChallengeResponse>
  register(req: RegisterRequest): Promise<RegisterResponse>
  updateEndpoints(req: { terminal_id: string; boot_id: string; endpoints: string[] }): Promise<void>
  ready(req: { terminal_id: string; boot_id: string }): Promise<void>
  token(req: { terminal_id: string }): Promise<{ control_plane: ControlPlaneCredential }>
  iceServers(req: { terminal_id: string }): Promise<{ ice_servers: IceServer[] }>
  devices(): Promise<{ devices: DeviceEntry[] }>
  signal(req: SignalRequest): Promise<SignalResponse>
  close(req: { terminal_id: string; peer_id?: string; reason?: string }): Promise<void>
  auditReport(req: { terminal_id: string; event: string; at: string; detail?: unknown }): Promise<void>
  terminalDetail(req: { terminal_id: string }): Promise<DeviceEntry>
  updateTerminalRemoteAccess(req: { terminal_id: string; allow_remote_access: boolean }): Promise<void>
  updateTerminalDisplayName(req: { terminal_id: string; display_name: string }): Promise<void>
}

/** Service `ctx.meshControlPlane` = 13 device-network methods + 3 terminal-report methods. */
export interface ControlPlaneAdapter extends DeviceNetPlatformApi {
  reportRegister(req: TerminalReportRegister): Promise<TerminalReportRegistered>
  reportHeartbeat(req: TerminalReportHeartbeat): Promise<{ heartbeat_interval_seconds?: number }>
  reportClose(req: { boot_id: string }): Promise<void>
}

/** `/v1/mesh` = native harness-control; `/client` = byte-compatible legacy prefix. */
export type ControlPlanePathPrefix = '/v1/mesh' | '/client'

export declare function createHttpControlPlaneAdapter(
  account: MeshAccountProvider,
  opts?: { pathPrefix?: ControlPlanePathPrefix },
): ControlPlaneAdapter

// ───────────────────────────── headless control ─────────────────────────────

/** Payload of `harness/credentials-injected`. */
export interface CredentialsInjected {
  controlPlaneUrl: string
  accessToken: string
  principal: MeshPrincipal
}

/** Payload of `harness/session-bootstrapped`. pluginContext is opaque to L1. */
export interface SessionBootstrapped {
  sessionId: string
  mode: 'cloud_host' | 'autonomous_agent' | 'standalone_pair'
  locked: boolean
  pluginContext: unknown
}

/** Service `ctx.harnessSessionContext`; resolve() walks up parentSession lineage. */
export interface HarnessSessionContext {
  resolve(sessionId: string): SessionBootstrapped | undefined
}

/** Shape of GET /internal/control/runtime-state (consumed by harness-supervisor). */
export interface RuntimeState {
  activeTurns: number
  activeTerminals: number
  draining: boolean
  liveStreams: number
}

// ───────────────────────────── protocol identifiers ─────────────────────────────

/** Preferred cross-device protocol id; legacy id negotiation is kept by harness-gatekeeper. */
export const HARNESS_DSH_PROTOCOL_V2 = 'harness.dsh.v2'
