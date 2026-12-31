import {
  V2_DEFAULT_GRACE_TTL_MS,
  V2_DEFAULT_RING_BUFFER_BYTES,
  V2_PROTOCOL_ID,
  resolveNegotiatedProtocols,
} from '../shared/v2-protocol'
import type { V2ByteStream } from '../shared/v2-session'
import {
  V2ResyncRequiredError,
  V2TransportClient,
  type V2TransportClientOptions,
} from '../shared/v2-transport-client'
import {
  NOOP_LOGGER,
  type DNChannelLike,
  type DisposeFn,
  type GatekeeperLogger,
  type GatekeeperNetworkLike,
} from './gatekeeper-types'

const DEFAULT_RECONNECT_DELAYS_MS = [100, 250, 500, 1_000, 2_000, 4_000, 8_000, 15_000, 30_000] as const
const RECONNECT_BUDGET_MARGIN_MS = 5_000
const UNSUPPORTED_CAPABILITY_TTL_MS = 5 * 60_000
const TRANSIENT_CAPABILITY_TTL_MS = 5_000
const DEFAULT_HANDSHAKE_TIMEOUT_MS = 8_000
const DEFAULT_OPEN_TIMEOUT_MS = 10_000
export const DEFAULT_ACQUIRE_TIMEOUT_MS = 15_000

export interface V2PeerCapability {
  readonly envId: string
  readonly v2Supported: boolean
  readonly negotiatedProtocol?: string
  readonly checkedAt: number
  readonly reason?: string
  readonly transient?: boolean
  readonly expiresAt?: number
}

export interface V2PeerClientPoolOptions {
  readonly openStream?: (envId: string, protocol: string) => Promise<V2ByteStream>
  readonly isPeerAllowed?: (envId: string) => boolean
  readonly protocol?: string
  readonly protocolAliases?: readonly string[]
  readonly reconnectDelaysMs?: readonly number[]
  readonly reconnectBudgetMs?: number
  readonly handshakeTimeoutMs?: number
  readonly openTimeoutMs?: number
  readonly acquireTimeoutMs?: number
  readonly ringBufferBytes?: number
  readonly graceTtlMs?: number
  readonly logger?: GatekeeperLogger
}

export interface V2AcquireOptions {
  readonly timeoutMs?: number
  readonly signal?: AbortSignal
}

export type V2PeerUnavailableCode =
  | 'peer/not-connected'
  | 'peer/v2-unsupported'
  | 'peer/connect-failed'
  | 'peer/resync-required'
  | 'peer/acquire-timeout'

export class V2PeerUnavailableError extends Error {
  readonly code: V2PeerUnavailableCode
  readonly status: number

  constructor(code: V2PeerUnavailableCode, status: number, message: string) {
    super(message)
    this.name = 'V2PeerUnavailableError'
    this.code = code
    this.status = status
  }
}

interface PoolEntry {
  readonly envId: string
  readonly client: V2TransportClient
  negotiatedProtocol: string
  connectPromise: Promise<V2TransportClient> | null
  reconnectPromise: Promise<boolean> | null
  evicted: boolean
  cancelSleep: (() => void) | null
  disposeListeners: Array<() => void>
}

export function wrapChannelAsV2ByteStream(channel: DNChannelLike): V2ByteStream {
  return {
    id: channel.id,
    read: () => channel.read(),
    write: (data) => channel.write(data),
    close: () => channel.close(),
    abort: (err) => channel.abort(err),
  }
}

function raceWithDeadline<T>(
  task: Promise<T>,
  timeoutMs: number | undefined,
  signal?: AbortSignal,
): Promise<{ readonly timedOut: false; readonly value: T } | { readonly timedOut: true; readonly aborted: boolean }> {
  void task.catch(() => undefined)
  const hasTimeout = typeof timeoutMs === 'number' && Number.isFinite(timeoutMs) && timeoutMs > 0
  if (!hasTimeout && !signal) {
    return task.then((value) => ({ timedOut: false as const, value }))
  }
  if (signal?.aborted) {
    return Promise.resolve({ timedOut: true as const, aborted: true })
  }

  return new Promise((resolve, reject) => {
    let settled = false
    let timer: ReturnType<typeof setTimeout> | null = null

    const cleanup = () => {
      if (timer !== null) {
        clearTimeout(timer)
        timer = null
      }
      if (signal) signal.removeEventListener('abort', onAbort)
    }

    const onAbort = () => {
      if (settled) return
      settled = true
      cleanup()
      resolve({ timedOut: true, aborted: true })
    }

    if (signal) signal.addEventListener('abort', onAbort, { once: true })
    if (hasTimeout) {
      timer = setTimeout(() => {
        if (settled) return
        settled = true
        cleanup()
        resolve({ timedOut: true, aborted: false })
      }, timeoutMs)
      timer.unref?.()
    }

    task.then(
      (value) => {
        if (settled) return
        settled = true
        cleanup()
        resolve({ timedOut: false, value })
      },
      (err) => {
        if (settled) return
        settled = true
        cleanup()
        reject(err)
      },
    )
  })
}

function sessionStateOf(client: V2TransportClient): string {
  return client.session.currentState
}

function classifyV2UnsupportedError(error: unknown): boolean {
  const msg = error instanceof Error ? error.message : String(error)
  const code = typeof (error as { code?: unknown })?.code === 'string'
    ? (error as { code: string }).code
    : ''
  const combined = `${code} ${msg}`.toLowerCase()
  return (
    combined.includes('unsupported')
    || combined.includes('no handler')
    || combined.includes('unknown protocol')
    || combined.includes('protocol not found')
    || combined.includes('not registered')
  )
}

function sleepCancelable(ms: number): { promise: Promise<boolean>; cancel: () => void } {
  let timer: ReturnType<typeof setTimeout> | null = null
  let resolveFn: ((completed: boolean) => void) | null = null
  const promise = new Promise<boolean>((resolve) => {
    resolveFn = resolve
    timer = setTimeout(() => {
      timer = null
      resolveFn = null
      resolve(true)
    }, ms)
    timer.unref?.()
  })
  return {
    promise,
    cancel: () => {
      if (timer) {
        clearTimeout(timer)
        timer = null
      }
      if (resolveFn) {
        const fn = resolveFn
        resolveFn = null
        fn(false)
      }
    },
  }
}

export class V2PeerClientPool {
  readonly protocol: string
  readonly protocols: readonly string[]
  readonly reconnectBudgetMs: number | undefined
  readonly acquireTimeoutMs: number
  private readonly logger: GatekeeperLogger
  private readonly reconnectDelaysMs: readonly number[]
  private readonly handshakeTimeoutMs: number
  private readonly openTimeoutMs: number
  private readonly ringBufferBytes: number
  private readonly graceTtlMs: number
  private customOpenStream?: (envId: string, protocol: string) => Promise<V2ByteStream>
  private customIsPeerAllowed?: (envId: string) => boolean
  private network: GatekeeperNetworkLike | null = null
  private networkDisposers: DisposeFn[] = []

  private readonly entries = new Map<string, PoolEntry>()
  private readonly capabilities = new Map<string, V2PeerCapability>()
  private readonly inflightProbes = new Map<string, Promise<V2PeerCapability>>()
  private readonly capabilityListeners = new Set<(cap: V2PeerCapability) => void>()
  private readonly evictListeners = new Set<(envId: string, reason: string) => void>()
  private disposed = false

  constructor(options: V2PeerClientPoolOptions = {}) {
    this.protocol = options.protocol ?? V2_PROTOCOL_ID
    this.protocols = resolveNegotiatedProtocols(this.protocol, options.protocolAliases)
    this.logger = options.logger ?? NOOP_LOGGER
    this.reconnectDelaysMs = options.reconnectDelaysMs ?? DEFAULT_RECONNECT_DELAYS_MS
    this.handshakeTimeoutMs = options.handshakeTimeoutMs ?? DEFAULT_HANDSHAKE_TIMEOUT_MS
    this.openTimeoutMs = options.openTimeoutMs ?? DEFAULT_OPEN_TIMEOUT_MS
    this.acquireTimeoutMs = options.acquireTimeoutMs ?? DEFAULT_ACQUIRE_TIMEOUT_MS
    this.ringBufferBytes = options.ringBufferBytes ?? V2_DEFAULT_RING_BUFFER_BYTES
    this.graceTtlMs = options.graceTtlMs ?? V2_DEFAULT_GRACE_TTL_MS
    this.reconnectBudgetMs = options.reconnectBudgetMs
      ?? (options.reconnectDelaysMs ? undefined : Math.max(30_000, this.graceTtlMs - RECONNECT_BUDGET_MARGIN_MS))
    this.customOpenStream = options.openStream
    this.customIsPeerAllowed = options.isPeerAllowed
  }

  bindDeviceNetwork(network: GatekeeperNetworkLike): DisposeFn {
    this.unbindDeviceNetwork()
    this.network = network

    const syncSnapshot = () => {
      if (this.disposed || !network.getDirectorySnapshot) return
      let snapshot
      try {
        snapshot = network.getDirectorySnapshot()
      } catch {
        return
      }
      const allowedNow = new Set<string>()
      for (const dev of snapshot.devices) {
        if (!dev.isLocal && dev.connection === 'connected' && dev.allowRemoteAccess === true) {
          allowedNow.add(dev.deviceNetId)
        }
      }
      for (const envId of [...this.entries.keys()]) {
        if (!allowedNow.has(envId)) {
          void this.evictPeer(envId, 'peer_disconnected')
        }
      }
      for (const envId of [...this.capabilities.keys()]) {
        if (!allowedNow.has(envId)) {
          this.capabilities.delete(envId)
        }
      }
      for (const envId of allowedNow) {
        if (!this.hasFreshCapability(envId) && !this.inflightProbes.has(envId)) {
          void this.probePeerV2(envId).catch(() => {})
        }
      }
    }

    const disposers: DisposeFn[] = []
    if (typeof network.subscribeDirectory === 'function') {
      disposers.push(network.subscribeDirectory(() => syncSnapshot()))
    }
    disposers.push(
      network.onInboundRevoked((peerDeviceNetId) => {
        if (peerDeviceNetId) {
          void this.evictPeer(peerDeviceNetId, 'peer_revoked')
        }
      }),
    )
    this.networkDisposers = disposers
    syncSnapshot()

    return () => {
      if (this.network === network) {
        this.unbindDeviceNetwork()
      }
    }
  }

  private unbindDeviceNetwork(): void {
    for (const dispose of this.networkDisposers.splice(0)) {
      try {
        dispose()
      } catch {
        // ignore
      }
    }
    this.network = null
  }

  onCapabilityChange(listener: (cap: V2PeerCapability) => void): () => void {
    this.capabilityListeners.add(listener)
    return () => {
      this.capabilityListeners.delete(listener)
    }
  }

  onPeerEvicted(listener: (envId: string, reason: string) => void): () => void {
    this.evictListeners.add(listener)
    return () => {
      this.evictListeners.delete(listener)
    }
  }

  private hasFreshCapability(envId: string): boolean {
    const cap = this.capabilities.get(envId)
    if (!cap) return false
    return cap.expiresAt === undefined || Date.now() < cap.expiresAt
  }

  getCapability(envId: string): V2PeerCapability | undefined {
    return this.capabilities.get(envId)
  }

  isPeerV2Supported(envId: string): boolean {
    const cap = this.capabilities.get(envId)
    if (cap && !cap.v2Supported && !this.hasFreshCapability(envId) && !this.inflightProbes.has(envId) && !this.disposed) {
      void this.probePeerV2(envId).catch(() => {})
    }
    return cap?.v2Supported === true
  }

  getCapabilitiesMap(): Record<string, V2PeerCapability> {
    return Object.fromEntries(this.capabilities.entries())
  }

  getActiveClient(envId: string): V2TransportClient | undefined {
    const entry = this.entries.get(envId)
    if (!entry || entry.evicted || entry.client.session.currentState === 'closed') {
      return undefined
    }
    return entry.client
  }

  isPeerAllowed(envId: string): boolean {
    if (this.disposed) return false
    if (this.customIsPeerAllowed) {
      return this.customIsPeerAllowed(envId)
    }
    if (this.network?.getDirectorySnapshot) {
      try {
        const snapshot = this.network.getDirectorySnapshot()
        const dev = snapshot.devices.find((d) => !d.isLocal && d.deviceNetId === envId)
        if (!dev) return false
        return dev.connection === 'connected' && dev.allowRemoteAccess === true
      } catch {
        return false
      }
    }
    return true
  }

  async probePeerV2(envId: string, options?: { force?: boolean }): Promise<V2PeerCapability> {
    if (!options?.force) {
      const existing = this.capabilities.get(envId)
      if (existing && this.hasFreshCapability(envId)) return existing
      const inflight = this.inflightProbes.get(envId)
      if (inflight) return inflight
    }

    const task = (async (): Promise<V2PeerCapability> => {
      if (!this.isPeerAllowed(envId)) {
        return {
          envId,
          v2Supported: false,
          checkedAt: Date.now(),
          reason: 'peer_not_connected',
        }
      }
      try {
        await this.acquire(envId)
        const entry = this.entries.get(envId)
        const cap: V2PeerCapability = {
          envId,
          v2Supported: true,
          negotiatedProtocol: entry?.negotiatedProtocol ?? this.protocol,
          checkedAt: Date.now(),
        }
        this.recordCapability(cap)
        return cap
      } catch (err) {
        const reason = err instanceof Error ? err.message : String(err)
        const definitive = err instanceof V2PeerUnavailableError && err.code === 'peer/v2-unsupported'
        const now = Date.now()
        const cap: V2PeerCapability = {
          envId,
          v2Supported: false,
          checkedAt: now,
          reason,
          ...(definitive ? {} : { transient: true }),
          expiresAt: now + (definitive ? UNSUPPORTED_CAPABILITY_TTL_MS : TRANSIENT_CAPABILITY_TTL_MS),
        }
        this.recordCapability(cap)
        return cap
      }
    })().finally(() => {
      if (this.inflightProbes.get(envId) === task) {
        this.inflightProbes.delete(envId)
      }
    })

    this.inflightProbes.set(envId, task)
    return task
  }

  async acquire(envId: string, options?: V2AcquireOptions): Promise<V2TransportClient> {
    if (this.disposed) {
      throw new V2PeerUnavailableError('peer/not-connected', 503, 'V2PeerClientPool is closed')
    }
    if (!this.isPeerAllowed(envId)) {
      throw new V2PeerUnavailableError('peer/not-connected', 503, `Peer "${envId}" is not connected or access is disabled`)
    }
    const deadlineMs = options?.timeoutMs ?? this.acquireTimeoutMs
    if (options?.signal?.aborted) {
      throw new V2PeerUnavailableError('peer/acquire-timeout', 504, `Acquire for peer "${envId}" was aborted`)
    }

    const existing = this.entries.get(envId)
    if (existing && !existing.evicted) {
      if (existing.connectPromise) {
        const raced = await raceWithDeadline(existing.connectPromise, deadlineMs, options?.signal)
        if (raced.timedOut) {
          throw new V2PeerUnavailableError(
            'peer/acquire-timeout',
            504,
            raced.aborted
              ? `Acquire for peer "${envId}" was aborted while connecting`
              : `Timed out after ${deadlineMs}ms waiting for peer "${envId}" connection`,
          )
        }
        return raced.value
      }
      if (existing.client.session.currentState === 'active') {
        return existing.client
      }
      if (existing.client.session.currentState === 'grace') {
        if (!existing.reconnectPromise) {
          this.handleSessionGrace(existing, 'acquire_during_grace')
        }
        if (existing.reconnectPromise) {
          const raced = await raceWithDeadline(existing.reconnectPromise, deadlineMs, options?.signal)
          if (raced.timedOut) {
            throw new V2PeerUnavailableError(
              'peer/acquire-timeout',
              504,
              raced.aborted
                ? `Acquire for peer "${envId}" was aborted during grace reconnect`
                : `Timed out after ${deadlineMs}ms waiting for peer "${envId}" reconnect`,
            )
          }
          if (raced.value && !existing.evicted && sessionStateOf(existing.client) === 'active') {
            return existing.client
          }
        }
        this.cleanupEntry(existing, 'grace_recovery_failed')
      } else {
        this.cleanupEntry(existing, 'stale_closed')
      }
    }

    const clientOptions: V2TransportClientOptions = {
      protocol: this.protocol,
      handshakeTimeoutMs: this.handshakeTimeoutMs,
      ringBufferBytes: this.ringBufferBytes,
      graceTtlMs: this.graceTtlMs,
    }
    const client = new V2TransportClient(clientOptions)
    const entry: PoolEntry = {
      envId,
      client,
      negotiatedProtocol: this.protocol,
      connectPromise: null,
      reconnectPromise: null,
      evicted: false,
      cancelSleep: null,
      disposeListeners: [],
    }

    const connectTask = (async (): Promise<V2TransportClient> => {
      let opened: { stream: V2ByteStream; protocol: string }
      try {
        opened = await this.openNegotiatedStream(envId)
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err)
        if (classifyV2UnsupportedError(err)) {
          this.recordCapability({
            envId,
            v2Supported: false,
            checkedAt: Date.now(),
            reason: msg,
            expiresAt: Date.now() + UNSUPPORTED_CAPABILITY_TTL_MS,
          })
          throw new V2PeerUnavailableError('peer/v2-unsupported', 501, `Peer "${envId}" does not support v2: ${msg}`)
        }
        throw new V2PeerUnavailableError('peer/connect-failed', 502, `Failed to open v2 stream to "${envId}": ${msg}`)
      }

      if (entry.evicted || this.disposed) {
        await opened.stream.close().catch(() => {})
        throw new V2PeerUnavailableError('peer/not-connected', 503, `Peer "${envId}" was evicted during handshake`)
      }

      entry.negotiatedProtocol = opened.protocol

      try {
        await client.connect(opened.stream, opened.protocol)
      } catch (err) {
        await opened.stream.close().catch(() => {})
        const msg = err instanceof Error ? err.message : String(err)
        if (err instanceof V2ResyncRequiredError) {
          throw new V2PeerUnavailableError('peer/resync-required', 503, msg)
        }
        if (classifyV2UnsupportedError(err)) {
          this.recordCapability({
            envId,
            v2Supported: false,
            checkedAt: Date.now(),
            reason: msg,
            expiresAt: Date.now() + UNSUPPORTED_CAPABILITY_TTL_MS,
          })
          throw new V2PeerUnavailableError('peer/v2-unsupported', 501, `Peer "${envId}" v2 handshake failed: ${msg}`)
        }
        throw new V2PeerUnavailableError('peer/connect-failed', 502, `Peer "${envId}" v2 handshake failed: ${msg}`)
      }

      if (entry.evicted || this.disposed) {
        await client.close('evicted_after_connect').catch(() => {})
        throw new V2PeerUnavailableError('peer/not-connected', 503, `Peer "${envId}" was evicted`)
      }

      this.recordCapability({
        envId,
        v2Supported: true,
        negotiatedProtocol: opened.protocol,
        checkedAt: Date.now(),
      })

      entry.disposeListeners.push(
        client.session.onGrace((reason) => {
          this.handleSessionGrace(entry, reason)
        }),
        client.session.onClose((reason) => {
          this.handleSessionClosed(entry, reason)
        }),
      )

      return client
    })()

    const managedConnectTask = connectTask.then(
      (connected) => {
        entry.connectPromise = null
        return connected
      },
      async (err) => {
        entry.connectPromise = null
        if (this.entries.get(envId) === entry) {
          this.entries.delete(envId)
        }
        await client.session.close('connect_failed').catch(() => {})
        throw err
      },
    )

    entry.connectPromise = managedConnectTask
    this.entries.set(envId, entry)

    const raced = await raceWithDeadline(managedConnectTask, deadlineMs, options?.signal)
    if (raced.timedOut) {
      throw new V2PeerUnavailableError(
        'peer/acquire-timeout',
        504,
        raced.aborted
          ? `Acquire for peer "${envId}" was aborted`
          : `Timed out after ${deadlineMs}ms connecting to peer "${envId}"`,
      )
    }
    return raced.value
  }

  async evictPeer(envId: string, reason = 'manual_disconnect'): Promise<void> {
    this.capabilities.delete(envId)
    const entry = this.entries.get(envId)
    if (entry) {
      entry.evicted = true
      entry.cancelSleep?.()
      entry.cancelSleep = null
      this.entries.delete(envId)
      for (const dispose of entry.disposeListeners.splice(0)) {
        try {
          dispose()
        } catch {
          // ignore
        }
      }
      await entry.client.close(reason).catch(() => {})
    }
    for (const listener of [...this.evictListeners]) {
      try {
        listener(envId, reason)
      } catch {
        // ignore
      }
    }
  }

  async closeAll(reason = 'pool_closed'): Promise<void> {
    this.disposed = true
    this.unbindDeviceNetwork()
    const envIds = [...this.entries.keys()]
    await Promise.all(envIds.map((envId) => this.evictPeer(envId, reason)))
    this.capabilities.clear()
    this.inflightProbes.clear()
  }

  private recordCapability(cap: V2PeerCapability): void {
    const prev = this.capabilities.get(cap.envId)
    this.capabilities.set(cap.envId, cap)
    if (!prev || prev.v2Supported !== cap.v2Supported) {
      for (const listener of [...this.capabilityListeners]) {
        try {
          listener(cap)
        } catch {
          // ignore
        }
      }
    }
  }

  /**
   * Dual-name protocol negotiation: attempts preferred `harness.dsh.v2` first,
   * then falls back through configured `protocolAliases` if peer reports unsupported protocol.
   */
  private async openNegotiatedStream(
    envId: string,
    preferredProtocol?: string,
  ): Promise<{ stream: V2ByteStream; protocol: string }> {
    const candidates = preferredProtocol
      ? [preferredProtocol, ...this.protocols.filter((p) => p !== preferredProtocol)]
      : [...this.protocols]

    let lastErr: unknown
    for (let i = 0; i < candidates.length; i++) {
      const proto = candidates[i]!
      try {
        const stream = await this.openUnderlyingStream(envId, proto)
        return { stream, protocol: proto }
      } catch (err) {
        lastErr = err
        if (i < candidates.length - 1 && classifyV2UnsupportedError(err)) {
          continue
        }
        throw err
      }
    }
    throw lastErr instanceof Error ? lastErr : new Error(String(lastErr ?? 'no v2 protocol candidates'))
  }

  private async openUnderlyingStream(envId: string, protocol: string): Promise<V2ByteStream> {
    if (this.customOpenStream) {
      return await this.customOpenStream(envId, protocol)
    }
    if (!this.network) {
      throw new Error('DeviceNet network service is unavailable')
    }
    const channel = await this.network.openChannel(envId, protocol, {
      timeoutMs: this.openTimeoutMs,
    })
    return wrapChannelAsV2ByteStream(channel)
  }

  private handleSessionGrace(entry: PoolEntry, reason: string): void {
    if (entry.evicted || this.disposed) return
    if (!this.isPeerAllowed(entry.envId)) {
      void this.evictPeer(entry.envId, 'peer_disallowed')
      return
    }
    if (entry.reconnectPromise) return

    this.logger.warn('v2-peer-pool: v2 stream interrupted, attempting lossless replay reconnect', {
      envId: entry.envId,
      reason,
      resumeSessionId: entry.client.resumeSessionId,
      lastReceivedSeq: entry.client.lastReceivedSeq,
    })

    const task = this.runReconnectLoop(entry).finally(() => {
      if (entry.reconnectPromise === task) {
        entry.reconnectPromise = null
      }
    })
    entry.reconnectPromise = task
  }

  private reconnectDelayFor(attempt: number, startedAt: number): number | null {
    const schedule = this.reconnectDelaysMs
    if (schedule.length === 0) return null
    if (this.reconnectBudgetMs === undefined) {
      return attempt < schedule.length ? schedule[attempt]! : null
    }
    const delay = schedule[Math.min(attempt, schedule.length - 1)]!
    const elapsed = Date.now() - startedAt
    if (elapsed + delay > this.reconnectBudgetMs) return null
    return delay
  }

  private async runReconnectLoop(entry: PoolEntry): Promise<boolean> {
    const startedAt = Date.now()
    for (let attempt = 0; ; attempt++) {
      const plannedDelayMs = this.reconnectDelayFor(attempt, startedAt)
      if (plannedDelayMs === null) break
      if (entry.evicted || this.disposed || entry.client.session.currentState !== 'grace') {
        return entry.client.session.currentState === 'active'
      }
      if (!this.isPeerAllowed(entry.envId)) {
        await this.evictPeer(entry.envId, 'peer_disconnected_during_reconnect')
        return false
      }

      if (plannedDelayMs > 0) {
        const waiter = sleepCancelable(plannedDelayMs)
        entry.cancelSleep = waiter.cancel
        const completed = await waiter.promise
        if (entry.cancelSleep === waiter.cancel) entry.cancelSleep = null
        if (!completed || entry.evicted || this.disposed) return false
      }

      if (entry.client.session.currentState !== 'grace') {
        return entry.client.session.currentState === 'active'
      }
      if (!this.isPeerAllowed(entry.envId)) {
        await this.evictPeer(entry.envId, 'peer_disconnected_during_reconnect')
        return false
      }

      let stream: V2ByteStream | null = null
      try {
        const opened = await this.openNegotiatedStream(entry.envId, entry.negotiatedProtocol)
        stream = opened.stream
        entry.negotiatedProtocol = opened.protocol
        if (entry.evicted || this.disposed || sessionStateOf(entry.client) !== 'grace') {
          await stream.close().catch(() => {})
          return sessionStateOf(entry.client) === 'active'
        }
        await entry.client.reconnect(stream, { protocol: entry.negotiatedProtocol })
        return true
      } catch (err) {
        if (stream) {
          await stream.close().catch(() => {})
        }
        if (err instanceof V2ResyncRequiredError) {
          await this.evictPeer(entry.envId, `resync_required:${err.reason}`)
          return false
        }
      }
    }

    if (!entry.evicted && !this.disposed) {
      await this.evictPeer(entry.envId, 'reconnect_budget_exhausted')
    }
    return false
  }

  private handleSessionClosed(entry: PoolEntry, reason: string): void {
    this.cleanupEntry(entry, reason)
  }

  private cleanupEntry(entry: PoolEntry, reason: string): void {
    entry.cancelSleep?.()
    entry.cancelSleep = null
    if (this.entries.get(entry.envId) === entry) {
      this.entries.delete(entry.envId)
    }
    for (const dispose of entry.disposeListeners.splice(0)) {
      try {
        dispose()
      } catch {
        // ignore
      }
    }
    if (!entry.evicted && reason.startsWith('go_away:')) {
      for (const listener of [...this.evictListeners]) {
        try {
          listener(entry.envId, reason)
        } catch {
          // ignore
        }
      }
    }
  }
}
