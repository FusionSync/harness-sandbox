import { ConnectionRpcProtocol } from '../../../harness-shared/src/client'

export interface RemoteDirectoryEntry {
  readonly name: string
  readonly path: string
  readonly isDirectory: boolean
  readonly hidden?: boolean
}

export interface RemoteDirectoryListValue {
  readonly path: string
  readonly parentPath: string | null
  readonly homePath: string
  readonly entries: readonly RemoteDirectoryEntry[]
}

export interface RemoteDirectoryMkdirValue {
  readonly path: string
  readonly name: string
}

export interface RemoteFileReadValue {
  readonly path: string
  readonly dataBase64: string
  readonly bytes: number
  readonly contentType?: string
}

export type HarnessRemoteFilesRpcSchema = {
  host: {}
  client: {
    listDirectory(deviceNetId: string, targetPath?: string, includeHidden?: boolean): RemoteDirectoryListValue
    mkdirDirectory(deviceNetId: string, parentPath: string, name: string): RemoteDirectoryMkdirValue
    readFile(deviceNetId: string, sessionId: string, filePath: string): RemoteFileReadValue
    writeFile(deviceNetId: string, sessionId: string, filePath: string, dataBase64: string): { ok: boolean; bytes: number }
  }
}

export const HarnessRemoteFilesRpc = new ConnectionRpcProtocol<HarnessRemoteFilesRpcSchema>('/harness-remote-files')
