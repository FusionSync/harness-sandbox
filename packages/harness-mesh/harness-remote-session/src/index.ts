/**
 * harness-remote-session — Host plugin entry.
 */

import type { HarnessDeviceNetService } from '../../harness-devicenet/src/host/service'
import type { HarnessGatekeeperService } from '../../harness-gatekeeper/src/index'
import {
  MeshServices,
  getContextService,
  resolveContextLogger,
  whenSignedIn,
  type MeshContextLike,
} from '../../harness-shared/src/index'
import { HarnessRemoteSessionHost } from './host/service'
import { HarnessRemoteSessionRpc } from './shared/rpc'

export * from './shared/rpc'
export * from './host/service'

export const name = 'harness-remote-session'
export const provide = 'harnessRemoteSession'

export function apply(ctx: MeshContextLike) {
  const logger = resolveContextLogger(ctx)
  return whenSignedIn(ctx, () => {
    const network = getContextService<HarnessDeviceNetService>(ctx, MeshServices.deviceNetwork)
    if (!network) {
      logger.warn('harness-remote-session: ctx.meshDeviceNetwork is unavailable')
      return () => {}
    }

    const host = new HarnessRemoteSessionHost({
      network,
      getGatekeeper: () => getContextService<HarnessGatekeeperService>(ctx, MeshServices.gatekeeper),
      logger,
    })

    const disposers: Array<() => void> = []
    const offProvide = ctx.provide?.('harnessRemoteSession', host)
    if (typeof offProvide === 'function') disposers.push(offProvide)

    if (ctx.connection?.fetch) {
      const rpc = HarnessRemoteSessionRpc.host(ctx)
      disposers.push(
        rpc.handle('getDiscoverySnapshot', () => host.getDiscoverySnapshot()),
        rpc.handle('refreshPeer', (envId) => host.refreshPeer(envId)),
        rpc.handle('createWorkspace', (envId, targetPath) => host.createWorkspace(envId, targetPath)),
        rpc.handle('createSession', (envId, params) => host.createSession(envId, params)),
        rpc.handle('promptSession', (envId, sid, text) => host.promptSession(envId, sid, text)),
        rpc.handle('cancelSession', (envId, sid) => host.cancelSession(envId, sid)),
        rpc.handle('evictPeer', (envId) => host.evictPeer(envId)),
        () => rpc.destroy(),
      )
    }

    return () => {
      for (const dispose of disposers.splice(0)) {
        try {
          dispose()
        } catch {
          // ignore
        }
      }
      host.dispose()
    }
  })
}
