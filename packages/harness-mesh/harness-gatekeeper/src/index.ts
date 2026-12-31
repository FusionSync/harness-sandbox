/**
 * harness-gatekeeper — Cordis plugin entry point.
 * Provides `ctx.harnessGatekeeper` (Core + V2ServerAdapter + DirectHttpAdapter + V2PeerClientPool + PeerProxyBridge).
 */

import {
  MeshServices,
  getContextService,
  resolveContextLogger,
  type DshConnectionLike,
  type DshWebServerLike,
  type MeshContextLike,
} from '../../harness-shared/src/index'
import { DirectHttpAdapter } from './host/direct-http-adapter'
import { GatekeeperCore } from './host/gatekeeper-core'
import type { GatekeeperConfig, GatekeeperNetworkLike } from './host/gatekeeper-types'
import { PeerProxyBridge } from './host/peer-proxy-bridge'
import { V2PeerClientPool } from './host/v2-peer-client-pool'
import { V2ServerAdapter } from './host/v2-server-adapter'

export * from './shared/index'
export * from './host/index'

export interface HarnessGatekeeperService {
  readonly core: GatekeeperCore
  readonly v2Server: V2ServerAdapter
  readonly peerPool: V2PeerClientPool
  readonly peerProxy: PeerProxyBridge
  readonly directAdapter?: DirectHttpAdapter
  getLiveStreamCount(): number
}

export const name = 'harness-gatekeeper'
export const provide = MeshServices.gatekeeper

export function apply(ctx: MeshContextLike, config: GatekeeperConfig = {}) {
  const logger = resolveContextLogger(ctx)
  const getWebServer = () => getContextService<DshWebServerLike>(ctx, 'webServer') ?? ctx.webServer
  const getConnection = () => getContextService<DshConnectionLike>(ctx, 'connection') ?? ctx.connection

  const headlessCtx = getContextService<{
    isAdmissionPaused?(): boolean
    isSessionLocked?(sessionId: string): boolean
  }>(ctx, MeshServices.sessionContext)

  const mergedConfig: GatekeeperConfig = {
    ...config,
    logger: config.logger ?? logger,
    isAdmissionPaused: config.isAdmissionPaused ?? (headlessCtx?.isAdmissionPaused ? () => headlessCtx.isAdmissionPaused!() : undefined),
    isSessionLocked: config.isSessionLocked ?? (headlessCtx?.isSessionLocked ? (sid) => headlessCtx.isSessionLocked!(sid) : undefined),
  }

  const core = new GatekeeperCore(mergedConfig, { getWebServer, getConnection })
  const v2Server = new V2ServerAdapter(core, {
    protocol: mergedConfig.protocol,
    protocolAliases: mergedConfig.protocolAliases,
    graceTtlMs: mergedConfig.graceTtlMs,
    ringBufferBytes: mergedConfig.ringBufferBytes,
  })
  const peerPool = new V2PeerClientPool({
    protocol: mergedConfig.protocol,
    protocolAliases: mergedConfig.protocolAliases,
    acquireTimeoutMs: mergedConfig.acquireTimeoutMs,
    graceTtlMs: mergedConfig.graceTtlMs,
    ringBufferBytes: mergedConfig.ringBufferBytes,
    logger,
  })
  const peerProxy = new PeerProxyBridge({
    pool: peerPool,
    webServer: getWebServer(),
    connection: getConnection(),
    acquireTimeoutMs: mergedConfig.acquireTimeoutMs,
    logger,
  })

  const disposers: Array<() => void> = []
  disposers.push(peerProxy.mount())

  // Entry B: start UDS or TCP direct adapter if configured via fd3, config, or env
  let directAdapter: DirectHttpAdapter | undefined
  const socketPath = core.socketPath
  const envPort = process.env.HARNESS_GATEKEEPER_PORT ? Number(process.env.HARNESS_GATEKEEPER_PORT) : undefined
  const listenPort = mergedConfig.listenPort ?? (envPort && Number.isFinite(envPort) ? envPort : undefined)
  if (socketPath || listenPort !== undefined) {
    directAdapter = new DirectHttpAdapter(core, {
      ...(socketPath ? { socketPath } : { host: mergedConfig.listenHost ?? '127.0.0.1', port: listenPort }),
    })
    void directAdapter.start().catch((err) => {
      logger.error('harness-gatekeeper: failed to start direct adapter', {
        error: err instanceof Error ? err.message : String(err),
      })
    })
  }

  // Bind to DeviceNetworkService if already present on ctx
  const bindNetwork = (network: GatekeeperNetworkLike | undefined) => {
    if (!network) return
    disposers.push(v2Server.bindDeviceNetwork(network))
    disposers.push(peerPool.bindDeviceNetwork(network))
  }
  const existingNet = getContextService<GatekeeperNetworkLike>(ctx, MeshServices.deviceNetwork)
  if (existingNet) {
    bindNetwork(existingNet)
  } else if (typeof ctx.inject === 'function') {
    const fiber = ctx.inject([MeshServices.deviceNetwork], (scope) => {
      const net = getContextService<GatekeeperNetworkLike>(scope, MeshServices.deviceNetwork)
      if (!net) return () => {}
      const d1 = v2Server.bindDeviceNetwork(net)
      const d2 = peerPool.bindDeviceNetwork(net)
      return () => {
        d1()
        d2()
      }
    })
    disposers.push(() => fiber.dispose())
  }

  const service: HarnessGatekeeperService = {
    core,
    v2Server,
    peerPool,
    peerProxy,
    ...(directAdapter ? { directAdapter } : {}),
    getLiveStreamCount() {
      return v2Server.liveStreamCount + (directAdapter?.activeWebSocketCount ?? 0)
    },
  }

  const disposeProvide = ctx.provide?.(MeshServices.gatekeeper, service)
  if (typeof disposeProvide === 'function') {
    disposers.push(disposeProvide)
  }

  return () => {
    for (const dispose of disposers.splice(0)) {
      try {
        dispose()
      } catch {
        // ignore
      }
    }
    void directAdapter?.stop()
    void v2Server.close()
    void peerPool.closeAll('plugin_disposed')
  }
}
