/**
 * harness-devicenet — Cordis host plugin entry point.
 * Provides `ctx.meshControlPlane` (default HTTP adapter) and `ctx.meshDeviceNetwork`.
 */

import {
  MeshServices,
  createHttpControlPlaneAdapter,
  getContextService,
  resolveContextLogger,
  whenSignedIn,
  type ControlPlaneAdapter,
  type MeshAccountProvider,
  type MeshContextLike,
} from '../../harness-shared/src/index'
import { HarnessDeviceNetService } from './host/service'
import type { HarnessDeviceNetConfig } from './host/types'
import { HarnessDeviceNetRpc } from './shared/rpc'

export * from './host/types'
export * from './host/mesh-reporter'
export * from './host/signal-client'
export * from './host/service'
export { HarnessDeviceNetRpc, type HarnessDeviceNetRpcSchema } from './shared/rpc'

export const name = 'harness-devicenet'
export const provide = MeshServices.deviceNetwork

export function apply(ctx: MeshContextLike, config: HarnessDeviceNetConfig = {}) {
  const logger = resolveContextLogger(ctx)

  return whenSignedIn(ctx, () => {
    const account = config.account ?? getContextService<MeshAccountProvider>(ctx, MeshServices.account)
    let controlPlane = config.controlPlane ?? getContextService<ControlPlaneAdapter>(ctx, MeshServices.controlPlane)
    const disposers: Array<() => void> = []

    if (!controlPlane && account) {
      controlPlane = createHttpControlPlaneAdapter(account, {
        pathPrefix: config.pathPrefix ?? '/v1/mesh',
      })
      const offCp = ctx.provide?.(MeshServices.controlPlane, controlPlane)
      if (typeof offCp === 'function') disposers.push(offCp)
    }

    if (!controlPlane) {
      logger.warn('harness-devicenet: neither ctx.meshControlPlane nor ctx.meshAccount is available')
      return () => {
        for (const d of disposers.splice(0)) d()
      }
    }

    const service = new HarnessDeviceNetService({
      ...config,
      account,
      controlPlane,
      logger: config.logger ?? logger,
    })

    const offNet = ctx.provide?.(MeshServices.deviceNetwork, service)
    if (typeof offNet === 'function') disposers.push(offNet)

    if (ctx.connection?.fetch) {
      const rpc = HarnessDeviceNetRpc.host(ctx)
      disposers.push(
        rpc.handle('listDevices', () => service.getDirectorySnapshot()),
        rpc.handle('refreshDevices', () => service.refreshDirectory()),
        rpc.handle('connect', (id) => service.connect(id)),
        rpc.handle('disconnect', (id) => service.disconnect(id)),
        rpc.handle('ping', (id) => service.ping(id)),
        rpc.handle('getLocalRemoteAccess', () => service.getLocalRemoteAccess()),
        rpc.handle('setLocalRemoteAccess', (enabled) => service.setLocalRemoteAccess(enabled)),
        rpc.handle('renameDevice', (tid, displayName) => service.renameDevice(tid, displayName)),
        () => rpc.destroy(),
      )
    }

    void service.start().catch((err) => {
      logger.error('harness-devicenet: startup failed', {
        error: err instanceof Error ? err.message : String(err),
      })
    })

    return () => {
      for (const dispose of disposers.splice(0)) {
        try {
          dispose()
        } catch {
          // ignore
        }
      }
      void service.stop()
    }
  })
}
