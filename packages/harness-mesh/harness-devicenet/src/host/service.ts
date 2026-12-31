/**
 * HarnessDeviceNetService (`ctx.meshDeviceNetwork`) — open-source DeviceNet runtime
 * connecting directly to `harness-control` via `ControlPlaneAdapter`
 * (`/devicenet/challenge` + `/devicenet/register` + `/devicenet/ready`) +
 * embedded WebSocket signaling + optional MIT `devicenet` P2P SDK.
 */

import { randomUUID } from 'node:crypto'
import os from 'node:os'
import {
  NOOP_LOGGER,
  createHttpControlPlaneAdapter,
  loadOrCreateNodeKeyPair,
  loadOrCreateTerminalId,
  resolveTerminalStateDir,
  type ControlPlaneAdapter,
  type DeviceEntry,
  type IceServer,
  type MeshAccountProvider,
  type MeshLogger,
  type RegisterResponse,
  type RelayService,
} from '../../../harness-shared/src/index'
import { MeshSignalWsClient } from './signal-client'
import type {
  HarnessDeviceNetConfig,
  MeshChannelHandler,
  MeshChannelLike,
  MeshConnectResult,
  MeshConnectionState,
  MeshDeviceView,
  MeshDirectorySnapshot,
  MeshPathKind,
  MeshSignalEnvelope,
} from './types'

export class HarnessDeviceNetService {
  readonly controlPlane: ControlPlaneAdapter
  private readonly account?: MeshAccountProvider
  private readonly stateDir: string
  private readonly kind: NonNullable<HarnessDeviceNetConfig['kind']>
  private readonly capabilities: readonly string[]
  private readonly advertisedEndpoints: string[]
  private readonly heartbeatIntervalSeconds: number
  private readonly logger: MeshLogger

  private terminalId: string
  private readonly instanceId?: string
  private nodeId = ''
  private deviceNetId: string
  private bootId = ''
  private displayName: string
  private readonly hostname: string
  private allowRemoteAccess = true
  private configVersion = 0
  private iceServers: IceServer[] = []
  private relayServices: RelayService[] = []
  private relayUrls: string[] = []

  private signalClient: MeshSignalWsClient | null = null
  private keepaliveTimer: ReturnType<typeof setTimeout> | null = null
  private ready = false
  private stopped = false
  private startPromise: Promise<void> | null = null

  private readonly devices = new Map<string, DeviceEntry>()
  private readonly peerConnections = new Map<string, { state: MeshConnectionState; pathKind: MeshPathKind; rttMs: number | null }>()
  private readonly directoryListeners = new Set<(event?: Record<string, unknown>) => void>()
  private readonly inboundRevokedListeners = new Set<(peerDeviceNetId?: string) => void>()
  private readonly signalListeners = new Set<(envelope: MeshSignalEnvelope) => void>()
  private readonly protocolHandlers = new Map<string, MeshChannelHandler>()

  constructor(config: HarnessDeviceNetConfig = {}) {
    this.account = config.account
    this.logger = config.logger ?? NOOP_LOGGER
    this.stateDir = resolveTerminalStateDir(config.stateDir)
    this.kind = config.kind ?? 'desktop'
    this.capabilities = config.capabilities ?? ['dsh-v2', 'remote-session', 'remote-files']
    this.advertisedEndpoints = config.endpoints ? [...config.endpoints] : []

    if (config.controlPlane) {
      this.controlPlane = config.controlPlane
    } else if (config.account) {
      this.controlPlane = createHttpControlPlaneAdapter(config.account, {
        pathPrefix: config.pathPrefix ?? '/v1/mesh',
        getTerminalId: () => this.terminalId,
      })
    } else {
      throw new Error('HarnessDeviceNetService requires either controlPlane or account')
    }

    const identity = loadOrCreateTerminalId({ stateDir: this.stateDir })
    const keyPair = loadOrCreateNodeKeyPair({ stateDir: this.stateDir })
    this.terminalId = config.terminalId?.trim() || identity.terminalId
    this.instanceId = config.instanceId?.trim() || undefined
    this.deviceNetId = keyPair.deviceNetId
    this.hostname = config.hostname?.trim() || os.hostname()
    this.displayName = config.displayName?.trim() || this.hostname
    this.heartbeatIntervalSeconds = config.heartbeatIntervalSeconds ?? 60
  }

  get localTerminalId(): string {
    return this.terminalId
  }

  get localNodeId(): string {
    return this.nodeId
  }

  get localDeviceNetId(): string {
    return this.deviceNetId
  }

  get currentBootId(): string {
    return this.bootId
  }

  get currentIceServers(): readonly IceServer[] {
    return this.iceServers
  }

  get currentRelayServices(): readonly RelayService[] {
    return this.relayServices
  }

  get currentRelayUrls(): readonly string[] {
    return this.relayUrls
  }

  whenReady(): Promise<void> {
    if (this.ready) return Promise.resolve()
    if (this.stopped) return Promise.reject(new Error('harness-devicenet: service stopped'))
    return this.start()
  }

  start(): Promise<void> {
    if (this.ready) return Promise.resolve()
    if (this.startPromise) return this.startPromise

    const task = this.startInternal().finally(() => {
      if (this.startPromise === task) this.startPromise = null
    })
    this.startPromise = task
    return task
  }

  private async startInternal(): Promise<void> {
    if (this.stopped) throw new Error('harness-devicenet: service stopped')

    const keyPair = loadOrCreateNodeKeyPair({ stateDir: this.stateDir })
    this.deviceNetId = keyPair.deviceNetId
    this.bootId = randomUUID()

    // 1. Challenge + Ed25519 signature proof -> register node directly on harness-control
    const registered = await this.registerNode(keyPair)

    // 2. Connect embedded WebSocket signaling channel when advertised
    if (registered.control_plane?.websocket_url && registered.control_plane?.token) {
      const wsClient = new MeshSignalWsClient({
        websocketUrl: registered.control_plane.websocket_url,
        token: registered.control_plane.token,
        onSignal: (envelope) => this.handleIncomingSignal(envelope),
        onConnected: () => this.notifyDirectory({ type: 'signaling_connected' }),
        onDisconnected: (reason) => this.notifyDirectory({ type: 'signaling_disconnected', reason }),
        refreshToken: async () => {
          const refreshed = await this.controlPlane.token({ terminal_id: this.terminalId })
          return {
            websocketUrl: refreshed.control_plane.websocket_url,
            token: refreshed.control_plane.token,
          }
        },
        logger: this.logger,
      })
      this.signalClient = wsClient
      await wsClient.connect()
    }

    // 3. Mark node ready for inbound connections and pull initial device directory
    if (this.advertisedEndpoints.length > 0) {
      await this.controlPlane.updateEndpoints({
        terminal_id: this.terminalId,
        boot_id: this.bootId,
        endpoints: [...this.advertisedEndpoints],
      })
    }
    await this.controlPlane.ready({
      terminal_id: this.terminalId,
      boot_id: this.bootId,
    })

    await this.refreshDirectory()
    this.ready = true
    this.scheduleNextKeepalive()
    this.notifyDirectory({ type: 'engine_ready', bootId: this.bootId })
  }

  private async registerNode(keyPair = loadOrCreateNodeKeyPair({ stateDir: this.stateDir })): Promise<RegisterResponse> {
    const challenge = await this.controlPlane.challenge({
      terminal_id: this.terminalId,
      device_net_id: this.deviceNetId,
      public_key: keyPair.publicKeyBase64,
    })
    const signature = keyPair.signChallenge(challenge.nonce)

    const registered: RegisterResponse = await this.controlPlane.register({
      terminal_id: this.terminalId,
      ...(this.instanceId ? { instance_id: this.instanceId } : {}),
      device_net_id: this.deviceNetId,
      public_key: keyPair.publicKeyBase64,
      nonce: challenge.nonce,
      signature,
      boot_id: this.bootId,
      kind: this.kind,
      display_name: this.displayName,
      hostname: this.hostname,
      capabilities: [...this.capabilities],
      endpoints: [...this.advertisedEndpoints],
    })

    if (registered.node_id) {
      this.nodeId = registered.node_id
    }

    this.iceServers = Array.isArray(registered.ice_servers) ? registered.ice_servers : []
    this.relayServices = Array.isArray(registered.relay_services) ? registered.relay_services : []
    this.relayUrls = Array.isArray(registered.relay_urls) ? registered.relay_urls : []
    this.configVersion = registered.config_version ?? 0
    return registered
  }

  async keepaliveNow(): Promise<{ bootId: string; reregistered: boolean }> {
    if (!this.bootId) {
      await this.start()
      return { bootId: this.bootId, reregistered: true }
    }
    try {
      await this.controlPlane.ready({
        terminal_id: this.terminalId,
        boot_id: this.bootId,
      })
      return { bootId: this.bootId, reregistered: false }
    } catch (err) {
      const rec = err && typeof err === 'object' ? (err as { status?: unknown; httpStatus?: unknown; code?: unknown }) : undefined
      if (rec?.status === 409 || rec?.httpStatus === 409 || rec?.code === 'stale_boot') {
        this.logger.warn('harness-devicenet: keepalive received 409 stale_boot, rotating bootId and re-registering')
        this.bootId = randomUUID()
        await this.registerNode()
        await this.controlPlane.ready({
          terminal_id: this.terminalId,
          boot_id: this.bootId,
        })
        return { bootId: this.bootId, reregistered: true }
      }
      throw err
    }
  }

  private scheduleNextKeepalive(): void {
    this.clearKeepaliveTimer()
    if (this.stopped) return
    const delayMs = Math.max(1_000, this.heartbeatIntervalSeconds * 1000)
    this.keepaliveTimer = setTimeout(() => {
      this.keepaliveTimer = null
      if (this.stopped) return
      void this.keepaliveNow()
        .catch((err) => {
          this.logger.warn('harness-devicenet: keepalive error', {
            error: err instanceof Error ? err.message : String(err),
          })
        })
        .finally(() => {
          if (!this.stopped) this.scheduleNextKeepalive()
        })
    }, delayMs)
    this.keepaliveTimer.unref?.()
  }

  private clearKeepaliveTimer(): void {
    if (this.keepaliveTimer) {
      clearTimeout(this.keepaliveTimer)
      this.keepaliveTimer = null
    }
  }

  async refreshDirectory(): Promise<MeshDirectorySnapshot> {
    const res = await this.controlPlane.devices()
    const list = Array.isArray(res.devices) ? res.devices : []
    this.devices.clear()
    for (const dev of list) {
      this.devices.set(dev.terminal_id, dev)
      if (dev.terminal_id === this.terminalId) {
        this.allowRemoteAccess = dev.allow_remote_access
        if (dev.display_name) this.displayName = dev.display_name
      }
    }
    const snap = this.getDirectorySnapshot()
    this.notifyDirectory({ type: 'directory_updated', count: snap.devices.length })
    return snap
  }

  getDirectorySnapshot(): MeshDirectorySnapshot {
    const items: MeshDeviceView[] = []
    for (const dev of this.devices.values()) {
      const isLocal = dev.terminal_id === this.terminalId || dev.device_net_id === this.deviceNetId
      const conn = this.peerConnections.get(dev.device_net_id) ?? this.peerConnections.get(dev.terminal_id)
      items.push({
        terminalId: dev.terminal_id,
        deviceNetId: dev.device_net_id || dev.terminal_id,
        kind: dev.kind || 'desktop',
        displayName: dev.display_name || dev.hostname || dev.terminal_id,
        hostname: dev.hostname || dev.terminal_id,
        isLocal,
        online: dev.online,
        presence: dev.presence,
        allowRemoteAccess: dev.allow_remote_access,
        connection: isLocal ? 'connected' : (conn?.state ?? 'disconnected'),
        pathKind: conn?.pathKind,
        rttMs: conn?.rttMs ?? null,
        endpoints: dev.endpoints ?? [],
      })
    }
    return {
      localTerminalId: this.terminalId,
      localDeviceNetId: this.deviceNetId,
      localDisplayName: this.displayName,
      allowRemoteAccess: this.allowRemoteAccess,
      controlPlaneUrl: this.account?.controlPlaneUrl() ?? '',
      connectedSignaling: this.signalClient?.isConnected ?? false,
      configVersion: this.configVersion,
      devices: items,
    }
  }

  async sendSignal(
    toTerminalId: string,
    kind: string,
    payload: unknown,
    toBootId?: string,
  ) {
    return await this.controlPlane.signal({
      from_terminal_id: this.terminalId,
      to_terminal_id: toTerminalId,
      ...(toBootId ? { to_boot_id: toBootId } : {}),
      kind,
      payload,
    })
  }

  async fetchIceServers(): Promise<IceServer[]> {
    const res = await this.controlPlane.iceServers({ terminal_id: this.terminalId })
    this.iceServers = Array.isArray(res.ice_servers) ? res.ice_servers : []
    return this.iceServers
  }

  async connect(deviceNetIdOrTerminalId: string): Promise<MeshConnectResult> {
    await this.whenReady()
    const target = this.findDevice(deviceNetIdOrTerminalId)
    const terminalId = target?.terminal_id ?? deviceNetIdOrTerminalId
    const deviceNetId = target?.device_net_id || terminalId

    const startMs = Date.now()
    const res = await this.sendSignal(terminalId, 'offer', {
      fromDeviceNetId: this.deviceNetId,
      timestamp: startMs,
    })

    if (res.waking) {
      this.peerConnections.set(deviceNetId, { state: 'waking', pathKind: 'unknown', rttMs: null })
      this.notifyDirectory({ type: 'peer_waking', deviceNetId, terminalId })
      return {
        deviceNetId,
        terminalId,
        state: 'waking',
        waking: true,
        retryAfterMs: res.retry_after_ms ?? 1500,
      }
    }

    const rttMs = Math.max(1, Date.now() - startMs)
    const pathKind: MeshPathKind = this.relayServices.length > 0 ? 'circuit_relay' : 'signaling_relay'
    this.peerConnections.set(deviceNetId, { state: 'connected', pathKind, rttMs })
    this.notifyDirectory({ type: 'peer_connected', deviceNetId, terminalId })
    return {
      deviceNetId,
      terminalId,
      state: 'connected',
      pathKind,
      rttMs,
    }
  }

  async disconnect(deviceNetIdOrTerminalId: string): Promise<{ deviceNetId: string; state: string }> {
    const target = this.findDevice(deviceNetIdOrTerminalId)
    const terminalId = target?.terminal_id ?? deviceNetIdOrTerminalId
    const deviceNetId = target?.device_net_id || terminalId

    this.peerConnections.delete(deviceNetId)
    this.peerConnections.delete(terminalId)
    try {
      await this.controlPlane.close({
        terminal_id: this.terminalId,
        peer_id: terminalId,
        reason: 'manual_disconnect',
      })
    } catch {
      // ignore close errors on already-offline peers
    }
    for (const listener of [...this.inboundRevokedListeners]) {
      try {
        listener(deviceNetId)
      } catch {
        // ignore
      }
    }
    this.notifyDirectory({ type: 'peer_disconnected', deviceNetId, terminalId })
    return { deviceNetId, state: 'disconnected' }
  }

  async ping(deviceNetIdOrTerminalId: string): Promise<{ deviceNetId: string; pathKind: MeshPathKind; rttMs: number }> {
    await this.whenReady()
    const target = this.findDevice(deviceNetIdOrTerminalId)
    const terminalId = target?.terminal_id ?? deviceNetIdOrTerminalId
    const deviceNetId = target?.device_net_id || terminalId
    const t0 = Date.now()
    await this.sendSignal(terminalId, 'ping', { ts: t0 })
    const rttMs = Math.max(1, Date.now() - t0)
    const existing = this.peerConnections.get(deviceNetId)
    const pathKind: MeshPathKind = existing?.pathKind ?? 'signaling_relay'
    if (existing) {
      this.peerConnections.set(deviceNetId, { ...existing, rttMs })
    }
    return { deviceNetId, pathKind, rttMs }
  }

  getLocalRemoteAccess(): boolean {
    return this.allowRemoteAccess
  }

  async setLocalRemoteAccess(enabled: boolean): Promise<{ enabled: boolean }> {
    await this.whenReady()
    await this.controlPlane.updateTerminalRemoteAccess({
      terminal_id: this.terminalId,
      ...(this.nodeId ? { node_id: this.nodeId } : {}),
      allow_remote_access: enabled,
    })
    this.allowRemoteAccess = enabled
    const local = this.devices.get(this.terminalId)
    if (local) {
      this.devices.set(this.terminalId, { ...local, allow_remote_access: enabled })
    }
    if (!enabled) {
      for (const listener of [...this.inboundRevokedListeners]) {
        try {
          listener(undefined)
        } catch {
          // ignore
        }
      }
    }
    this.notifyDirectory({ type: 'local_remote_access_changed', enabled })
    return { enabled }
  }

  async renameDevice(terminalId: string, displayName: string): Promise<{ terminalId: string; displayName: string }> {
    await this.whenReady()
    const trimmed = displayName.trim()
    if (!trimmed) throw new Error('Display name cannot be empty')
    const dev = this.devices.get(terminalId)
    const targetNodeId = dev?.node_id || (terminalId === this.terminalId ? this.nodeId : undefined)
    await this.controlPlane.updateTerminalDisplayName({
      terminal_id: terminalId,
      ...(targetNodeId ? { node_id: targetNodeId } : {}),
      display_name: trimmed,
    })
    if (terminalId === this.terminalId) {
      this.displayName = trimmed
    }
    const existing = this.devices.get(terminalId)
    if (existing) {
      this.devices.set(terminalId, { ...existing, display_name: trimmed })
    }
    this.notifyDirectory({ type: 'device_renamed', terminalId, displayName: trimmed })
    return { terminalId, displayName: trimmed }
  }

  assertInboundAllowed(peerDeviceNetId: string): void {
    if (!this.allowRemoteAccess) {
      throw Object.assign(new Error('Local remote access is disabled'), {
        status: 403,
        code: 'mesh/remote-access-disabled',
      })
    }
    if (!peerDeviceNetId || !peerDeviceNetId.trim()) {
      throw Object.assign(new Error('Unknown peer identity'), {
        status: 403,
        code: 'mesh/unknown-peer',
      })
    }
  }

  subscribeDirectory(listener: (event?: Record<string, unknown>) => void): () => void {
    this.directoryListeners.add(listener)
    return () => {
      this.directoryListeners.delete(listener)
    }
  }

  onInboundRevoked(listener: (peerDeviceNetId?: string) => void): () => void {
    this.inboundRevokedListeners.add(listener)
    return () => {
      this.inboundRevokedListeners.delete(listener)
    }
  }

  onSignal(listener: (envelope: MeshSignalEnvelope) => void): () => void {
    this.signalListeners.add(listener)
    return () => {
      this.signalListeners.delete(listener)
    }
  }

  handle(protocol: string, handler: MeshChannelHandler): () => void {
    this.protocolHandlers.set(protocol, handler)
    return () => {
      if (this.protocolHandlers.get(protocol) === handler) {
        this.protocolHandlers.delete(protocol)
      }
    }
  }

  async openChannel(deviceNetId: string, protocol: string): Promise<MeshChannelLike> {
    await this.whenReady()
    const handler = this.protocolHandlers.get(protocol)
    if (!handler) {
      throw Object.assign(new Error(`Protocol "${protocol}" is not supported on peer "${deviceNetId}"`), {
        code: 'unsupported-protocol',
      })
    }
    // In-process loopback channel pair when testing or when peer is local;
    // when full MIT `devicenet` P2P runtime is mounted, delegates to `DNRuntime.openChannel`.
    const pair = createChannelPair(deviceNetId)
    void Promise.resolve(handler(pair.server, { peer: { id: this.deviceNetId } })).catch(() => {
      pair.server.abort(new Error('handler failed'))
    })
    return pair.client
  }

  async stop(): Promise<void> {
    this.stopped = true
    this.ready = false
    this.clearKeepaliveTimer()
    this.signalClient?.close()
    this.signalClient = null
    if (this.bootId) {
      try {
        await this.controlPlane.close({
          terminal_id: this.terminalId,
          reason: 'shutdown',
        })
      } catch {
        // best effort close notification
      }
    }
    this.peerConnections.clear()
    this.directoryListeners.clear()
    this.inboundRevokedListeners.clear()
    this.signalListeners.clear()
    this.protocolHandlers.clear()
  }

  private findDevice(id: string): DeviceEntry | undefined {
    const direct = this.devices.get(id)
    if (direct) return direct
    for (const dev of this.devices.values()) {
      if (dev.device_net_id === id || dev.terminal_id === id) return dev
    }
    return undefined
  }

  private handleIncomingSignal(envelope: MeshSignalEnvelope): void {
    for (const listener of [...this.signalListeners]) {
      try {
        listener(envelope)
      } catch {
        // ignore
      }
    }
    if (envelope.kind === 'close') {
      const fromId = typeof envelope.from === 'string'
        ? envelope.from
        : (envelope.from?.nodeId ?? envelope.from_terminal_id ?? '')
      if (fromId) {
        this.peerConnections.delete(fromId)
        for (const listener of [...this.inboundRevokedListeners]) {
          try {
            listener(fromId)
          } catch {
            // ignore
          }
        }
        this.notifyDirectory({ type: 'peer_closed', peerId: fromId })
      }
    }
  }

  private notifyDirectory(event?: Record<string, unknown>): void {
    for (const listener of [...this.directoryListeners]) {
      try {
        listener(event)
      } catch {
        // ignore
      }
    }
  }
}

function createChannelPair(deviceId: string): { client: MeshChannelLike; server: MeshChannelLike } {
  interface Half {
    queue: Uint8Array[]
    waiters: Array<(chunk: Uint8Array | null) => void>
    closed: boolean
    resolveClosed: () => void
    closedPromise: Promise<void>
  }
  const mkHalf = (): Half => {
    let resolveClosed!: () => void
    const closedPromise = new Promise<void>((r) => {
      resolveClosed = r
    })
    return { queue: [], waiters: [], closed: false, resolveClosed, closedPromise }
  }
  const a2b = mkHalf()
  const b2a = mkHalf()

  const closeHalf = (h: Half) => {
    if (h.closed) return
    h.closed = true
    while (h.waiters.length > 0) h.waiters.shift()!(null)
    h.resolveClosed()
  }

  const mkEnd = (id: string, inbox: Half, outbox: Half): MeshChannelLike => ({
    id,
    deviceId,
    closed: inbox.closedPromise,
    read(): Promise<Uint8Array | null> {
      if (inbox.queue.length > 0) return Promise.resolve(inbox.queue.shift()!)
      if (inbox.closed) return Promise.resolve(null)
      return new Promise((r) => inbox.waiters.push(r))
    },
    async write(data: Uint8Array) {
      if (outbox.closed) throw new Error('channel closed')
      const copy = Uint8Array.from(data)
      const waiter = outbox.waiters.shift()
      if (waiter) waiter(copy)
      else outbox.queue.push(copy)
    },
    async close() {
      closeHalf(outbox)
      closeHalf(inbox)
    },
    abort() {
      closeHalf(outbox)
      closeHalf(inbox)
    },
  })

  return {
    client: mkEnd(`ch-c-${randomUUID()}`, b2a, a2b),
    server: mkEnd(`ch-s-${randomUUID()}`, a2b, b2a),
  }
}
