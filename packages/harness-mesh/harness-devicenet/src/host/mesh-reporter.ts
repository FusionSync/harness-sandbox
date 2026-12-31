/**
 * Built-in MeshReporter: manages terminal registration (`reportRegister`),
 * periodic heartbeat (`reportHeartbeat`), automatic HTTP 409 (`stale_boot`)
 * generation rotation + re-registration, and graceful shutdown (`reportClose`).
 */

import { randomUUID } from 'node:crypto'
import os from 'node:os'
import {
  NOOP_LOGGER,
  loadOrCreateTerminalId,
  type ControlPlaneAdapter,
  type MeshLogger,
} from '../../../harness-shared/src/index'

export interface MeshReporterOptions {
  readonly controlPlane: ControlPlaneAdapter
  readonly stateDir?: string
  readonly terminalId?: string
  readonly hostname?: string
  readonly platform?: string
  readonly version?: string
  readonly extra?: unknown
  readonly defaultHeartbeatSeconds?: number
  readonly logger?: MeshLogger
}

export interface MeshRegistrationInfo {
  readonly terminalId: string
  readonly bootId: string
  readonly heartbeatIntervalSeconds: number
}

function isConflict409(error: unknown): boolean {
  if (!error || typeof error !== 'object') return false
  const rec = error as { status?: unknown; httpStatus?: unknown; code?: unknown }
  return rec.status === 409 || rec.httpStatus === 409 || rec.code === 'stale_boot'
}

export class MeshReporter {
  private readonly controlPlane: ControlPlaneAdapter
  private readonly stateDir?: string
  private readonly terminalIdOverride?: string
  private readonly hostname: string
  private readonly platform: string
  private readonly version: string
  private readonly extra?: unknown
  private readonly defaultHeartbeatSeconds: number
  private readonly logger: MeshLogger

  private terminalId = ''
  private bootId = ''
  private heartbeatIntervalSeconds: number
  private heartbeatTimer: ReturnType<typeof setTimeout> | null = null
  private started = false
  private stopped = false
  private registerPromise: Promise<MeshRegistrationInfo> | null = null
  private readonly registeredListeners = new Set<(info: MeshRegistrationInfo) => void>()

  constructor(options: MeshReporterOptions) {
    this.controlPlane = options.controlPlane
    this.stateDir = options.stateDir
    this.terminalIdOverride = options.terminalId?.trim() || undefined
    this.hostname = options.hostname?.trim() || os.hostname()
    this.platform = options.platform?.trim() || `${process.platform}-${process.arch}`
    this.version = options.version?.trim() || '0.1.0'
    this.extra = options.extra
    this.defaultHeartbeatSeconds = options.defaultHeartbeatSeconds ?? 60
    this.heartbeatIntervalSeconds = this.defaultHeartbeatSeconds
    this.logger = options.logger ?? NOOP_LOGGER
  }

  getTerminalId(): string {
    if (this.terminalId) return this.terminalId
    if (this.terminalIdOverride) return this.terminalIdOverride
    return loadOrCreateTerminalId({ stateDir: this.stateDir }).terminalId
  }

  getBootId(): string {
    return this.bootId
  }

  onRegistered(listener: (info: MeshRegistrationInfo) => void): () => void {
    this.registeredListeners.add(listener)
    return () => {
      this.registeredListeners.delete(listener)
    }
  }

  async start(): Promise<MeshRegistrationInfo> {
    if (this.stopped) {
      throw new Error('MeshReporter: already stopped')
    }
    this.started = true
    return await this.registerOnce()
  }

  async whenRegistered(): Promise<MeshRegistrationInfo> {
    if (this.terminalId && this.bootId && !this.registerPromise) {
      return {
        terminalId: this.terminalId,
        bootId: this.bootId,
        heartbeatIntervalSeconds: this.heartbeatIntervalSeconds,
      }
    }
    return await this.registerOnce()
  }

  async reregister(): Promise<MeshRegistrationInfo> {
    this.clearTimer()
    this.bootId = ''
    return await this.registerOnce()
  }

  async heartbeatNow(): Promise<{ heartbeatIntervalSeconds: number; reregistered: boolean }> {
    if (!this.terminalId || !this.bootId) {
      const reg = await this.registerOnce()
      return { heartbeatIntervalSeconds: reg.heartbeatIntervalSeconds, reregistered: true }
    }
    try {
      const res = await this.controlPlane.reportHeartbeat({
        terminal_id: this.terminalId,
        boot_id: this.bootId,
      })
      if (typeof res.heartbeat_interval_seconds === 'number' && res.heartbeat_interval_seconds > 0) {
        this.heartbeatIntervalSeconds = res.heartbeat_interval_seconds
      }
      return { heartbeatIntervalSeconds: this.heartbeatIntervalSeconds, reregistered: false }
    } catch (err) {
      if (isConflict409(err)) {
        this.logger.warn('harness-devicenet: heartbeat received 409 stale_boot, rotating bootId and re-registering')
        const reg = await this.reregister()
        return { heartbeatIntervalSeconds: reg.heartbeatIntervalSeconds, reregistered: true }
      }
      throw err
    }
  }

  async stop(): Promise<void> {
    this.stopped = true
    this.clearTimer()
    const currentBootId = this.bootId
    if (this.started && currentBootId) {
      try {
        await this.controlPlane.reportClose({ boot_id: currentBootId })
      } catch {
        // best effort close notification
      }
    }
    this.registeredListeners.clear()
  }

  private registerOnce(): Promise<MeshRegistrationInfo> {
    if (this.registerPromise) return this.registerPromise
    const task = (async (): Promise<MeshRegistrationInfo> => {
      const localTerminalId = this.terminalIdOverride ?? loadOrCreateTerminalId({ stateDir: this.stateDir }).terminalId
      const nextBootId = randomUUID()
      const res = await this.controlPlane.reportRegister({
        boot_id: nextBootId,
        hostname: this.hostname,
        platform: this.platform,
        version: this.version,
        ...(this.extra !== undefined ? { extra: this.extra } : {}),
      })

      this.terminalId = this.terminalIdOverride || (res.terminal_id && res.terminal_id.trim()) || localTerminalId
      this.bootId = nextBootId
      this.heartbeatIntervalSeconds =
        typeof res.heartbeat_interval_seconds === 'number' && res.heartbeat_interval_seconds > 0
          ? res.heartbeat_interval_seconds
          : this.defaultHeartbeatSeconds

      const info: MeshRegistrationInfo = {
        terminalId: this.terminalId,
        bootId: this.bootId,
        heartbeatIntervalSeconds: this.heartbeatIntervalSeconds,
      }
      for (const listener of [...this.registeredListeners]) {
        try {
          listener(info)
        } catch {
          // ignore
        }
      }
      if (!this.stopped) {
        this.scheduleNextHeartbeat()
      }
      return info
    })().finally(() => {
      if (this.registerPromise === task) {
        this.registerPromise = null
      }
    })
    this.registerPromise = task
    return task
  }

  private scheduleNextHeartbeat(): void {
    this.clearTimer()
    if (this.stopped) return
    const delayMs = Math.max(1_000, this.heartbeatIntervalSeconds * 1000)
    this.heartbeatTimer = setTimeout(() => {
      this.heartbeatTimer = null
      if (this.stopped) return
      void this.heartbeatNow()
        .catch((err) => {
          this.logger.warn('harness-devicenet: heartbeat error', {
            error: err instanceof Error ? err.message : String(err),
          })
        })
        .finally(() => {
          if (!this.stopped) this.scheduleNextHeartbeat()
        })
    }, delayMs)
    this.heartbeatTimer.unref?.()
  }

  private clearTimer(): void {
    if (this.heartbeatTimer) {
      clearTimeout(this.heartbeatTimer)
      this.heartbeatTimer = null
    }
  }
}
