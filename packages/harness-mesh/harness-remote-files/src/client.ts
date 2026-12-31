/**
 * harness-remote-files/client — Browser-side remote directory browsing & file service.
 */

import { type MeshContextLike } from '../../harness-shared/src/client'
import {
  HarnessRemoteFilesRpc,
  type RemoteDirectoryEntry,
  type RemoteDirectoryListValue,
  type RemoteDirectoryMkdirValue,
  type RemoteFileReadValue,
} from './shared/rpc'

export {
  HarnessRemoteFilesRpc,
  type RemoteDirectoryEntry,
  type RemoteDirectoryListValue,
  type RemoteDirectoryMkdirValue,
  type RemoteFileReadValue,
}

export interface HarnessRemoteFilesClientService {
  listDirectory(deviceNetId: string, targetPath?: string, includeHidden?: boolean): Promise<RemoteDirectoryListValue>
  mkdirDirectory(deviceNetId: string, parentPath: string, name: string): Promise<RemoteDirectoryMkdirValue>
  readFile(deviceNetId: string, sessionId: string, filePath: string): Promise<RemoteFileReadValue>
  writeFile(deviceNetId: string, sessionId: string, filePath: string, dataBase64: string): Promise<{ ok: boolean; bytes: number }>
}

export function createRemoteFilesClientService(ctx: MeshContextLike): HarnessRemoteFilesClientService {
  const requireRpc = () => {
    if (!ctx.connection?.rpc) throw new Error('harness-remote-files: connection RPC unavailable')
    return HarnessRemoteFilesRpc.client(ctx)
  }

  return {
    listDirectory: (deviceNetId, targetPath, includeHidden) =>
      requireRpc().invoke('listDirectory', deviceNetId, targetPath, includeHidden),
    mkdirDirectory: (deviceNetId, parentPath, dirName) =>
      requireRpc().invoke('mkdirDirectory', deviceNetId, parentPath, dirName),
    readFile: (deviceNetId, sessionId, filePath) =>
      requireRpc().invoke('readFile', deviceNetId, sessionId, filePath),
    writeFile: (deviceNetId, sessionId, filePath, dataBase64) =>
      requireRpc().invoke('writeFile', deviceNetId, sessionId, filePath, dataBase64),
  }
}

export const name = 'harness-remote-files'
export const provide = 'harnessRemoteFiles'

export function apply(ctx: MeshContextLike) {
  const service = createRemoteFilesClientService(ctx)
  const offProvide = ctx.provide?.('harnessRemoteFiles', service)
  return () => {
    if (typeof offProvide === 'function') offProvide()
  }
}
