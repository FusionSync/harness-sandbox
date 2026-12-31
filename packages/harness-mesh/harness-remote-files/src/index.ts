/**
 * harness-remote-files — Host plugin entry.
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
import { HarnessRemoteFilesHost } from './host/service'
import { HarnessRemoteFilesRpc } from './shared/rpc'

export * from './shared/rpc'
export * from './host/service'

export const name = 'harness-remote-files'
export const provide = 'harnessRemoteFiles'

export function apply(ctx: MeshContextLike) {
  const logger = resolveContextLogger(ctx)
  return whenSignedIn(ctx, () => {
    const network = getContextService<HarnessDeviceNetService>(ctx, MeshServices.deviceNetwork)
    if (!network) {
      logger.warn('harness-remote-files: ctx.meshDeviceNetwork is unavailable')
      return () => {}
    }

    const host = new HarnessRemoteFilesHost({
      network,
      getGatekeeper: () => getContextService<HarnessGatekeeperService>(ctx, MeshServices.gatekeeper),
      logger,
    })

    const disposers: Array<() => void> = []
    const offProvide = ctx.provide?.('harnessRemoteFiles', host)
    if (typeof offProvide === 'function') disposers.push(offProvide)

    if (ctx.connection?.fetch) {
      const rpc = HarnessRemoteFilesRpc.host(ctx)
      disposers.push(
        rpc.handle('listDirectory', (envId, targetPath, includeHidden) =>
          host.listDirectory(envId, targetPath, includeHidden)),
        rpc.handle('mkdirDirectory', (envId, parentPath, dirName) =>
          host.mkdirDirectory(envId, parentPath, dirName)),
        rpc.handle('readFile', (envId, sid, filePath) => host.readFile(envId, sid, filePath)),
        rpc.handle('writeFile', (envId, sid, filePath, b64) => host.writeFile(envId, sid, filePath, b64)),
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
