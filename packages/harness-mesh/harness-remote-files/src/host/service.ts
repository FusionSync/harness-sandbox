/**
 * HarnessRemoteFilesHost — lightweight pre-workspace directory browsing (`directoryList` /
 * `directoryMkdir`) and remote workspace file read/write over `harness-gatekeeper` v2.
 */

import fs from 'node:fs/promises'
import os from 'node:os'
import path from 'node:path'
import type { HarnessDeviceNetService } from '../../../harness-devicenet/src/host/service'
import type { HarnessGatekeeperService } from '../../../harness-gatekeeper/src/index'
import { NOOP_LOGGER, type MeshLogger } from '../../../harness-shared/src/index'
import type {
  RemoteDirectoryEntry,
  RemoteDirectoryListValue,
  RemoteDirectoryMkdirValue,
  RemoteFileReadValue,
} from '../shared/rpc'

export const REMOTE_FILES_PROTOCOL = 'harness.remote-files.v1'

export class HarnessRemoteFilesHost {
  private readonly network: HarnessDeviceNetService
  private readonly getGatekeeper: () => HarnessGatekeeperService | undefined
  private readonly logger: MeshLogger
  private readonly disposers: Array<() => void> = []

  constructor(options: {
    network: HarnessDeviceNetService
    getGatekeeper?: () => HarnessGatekeeperService | undefined
    logger?: MeshLogger
  }) {
    this.network = options.network
    this.getGatekeeper = options.getGatekeeper ?? (() => undefined)
    this.logger = options.logger ?? NOOP_LOGGER
  }

  /**
   * Lists directories on a remote peer before a workspace is created.
   * Uses native v2 `/api/workspace/directoryList` when available, or falls back to
   * local/direct peer listing when targeting the local node.
   */
  async listDirectory(
    deviceNetId: string,
    targetPath?: string,
    includeHidden = false,
  ): Promise<RemoteDirectoryListValue> {
    if (deviceNetId === this.network.localDeviceNetId) {
      return await this.listLocalDirectory(targetPath, includeHidden)
    }

    const gk = this.getGatekeeper()
    if (!gk) throw new Error('harness-remote-files: harnessGatekeeper is unavailable')
    const client = await gk.peerPool.acquire(deviceNetId)
    const res = await client.request({
      method: 'POST',
      path: '/api/workspace/directoryList',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({
        ...(targetPath ? { path: targetPath } : {}),
        includeHidden,
      }),
    })
    if (res.status < 200 || res.status >= 300) {
      throw Object.assign(
        new Error(`Remote directoryList failed with HTTP ${res.status}: ${res.text()}`),
        { status: res.status, code: res.status === 404 || res.status === 501 ? 'remote-files/unsupported-operation' : 'remote-files/failed' },
      )
    }
    const data = res.json<Partial<RemoteDirectoryListValue>>()
    const currentPath = data.path ?? targetPath ?? '/'
    const parent = data.parentPath !== undefined
      ? data.parentPath
      : (path.posix.dirname(currentPath) !== currentPath ? path.posix.dirname(currentPath) : null)
    return {
      path: currentPath,
      parentPath: parent,
      homePath: data.homePath ?? currentPath,
      entries: Array.isArray(data.entries) ? data.entries : [],
    }
  }

  async mkdirDirectory(
    deviceNetId: string,
    parentPath: string,
    name: string,
  ): Promise<RemoteDirectoryMkdirValue> {
    if (!name || /[/\\\0]/.test(name) || name === '.' || name === '..') {
      throw Object.assign(new Error('Invalid folder name'), { code: 'remote-files/invalid-name' })
    }
    if (deviceNetId === this.network.localDeviceNetId) {
      const target = path.join(path.resolve(parentPath), name)
      await fs.mkdir(target, { recursive: false })
      return { path: target, name }
    }

    const gk = this.getGatekeeper()
    if (!gk) throw new Error('harness-remote-files: harnessGatekeeper is unavailable')
    const client = await gk.peerPool.acquire(deviceNetId)
    const res = await client.request({
      method: 'POST',
      path: '/api/workspace/directoryMkdir',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ parentPath, name }),
    })
    if (res.status < 200 || res.status >= 300) {
      throw Object.assign(
        new Error(`Remote directoryMkdir failed with HTTP ${res.status}: ${res.text()}`),
        { status: res.status, code: res.status === 404 || res.status === 501 ? 'remote-files/unsupported-operation' : 'remote-files/failed' },
      )
    }
    const data = res.json<{ path?: string }>()
    return {
      path: data.path ?? path.posix.join(parentPath, name),
      name,
    }
  }

  async readFile(deviceNetId: string, sessionId: string, filePath: string): Promise<RemoteFileReadValue> {
    const gk = this.getGatekeeper()
    if (!gk) throw new Error('harness-remote-files: harnessGatekeeper is unavailable')
    const client = await gk.peerPool.acquire(deviceNetId)
    const query = new URLSearchParams({ sessionId, path: filePath }).toString()
    const res = await client.request({
      method: 'GET',
      path: `/sidebar/file?${query}`,
    })
    if (res.status < 200 || res.status >= 300) {
      throw new Error(`Remote file read failed with HTTP ${res.status}`)
    }
    const ct = res.headers['content-type']
    return {
      path: filePath,
      dataBase64: res.body.toString('base64'),
      bytes: res.body.byteLength,
      ...(typeof ct === 'string' ? { contentType: ct } : {}),
    }
  }

  async writeFile(
    deviceNetId: string,
    sessionId: string,
    filePath: string,
    dataBase64: string,
  ): Promise<{ ok: boolean; bytes: number }> {
    const gk = this.getGatekeeper()
    if (!gk) throw new Error('harness-remote-files: harnessGatekeeper is unavailable')
    const client = await gk.peerPool.acquire(deviceNetId)
    const body = Buffer.from(dataBase64, 'base64')
    const query = new URLSearchParams({ sessionId, path: filePath }).toString()
    const res = await client.request({
      method: 'POST',
      path: `/sidebar/write?${query}`,
      headers: { 'content-type': 'application/octet-stream' },
      body,
    })
    if (res.status < 200 || res.status >= 300) {
      throw new Error(`Remote file write failed with HTTP ${res.status}`)
    }
    return { ok: true, bytes: body.byteLength }
  }

  private async listLocalDirectory(targetPath?: string, includeHidden = false): Promise<RemoteDirectoryListValue> {
    const homePath = os.homedir()
    const current = path.resolve(targetPath?.trim() || homePath)
    const dirents = await fs.readdir(current, { withFileTypes: true })
    const entries: RemoteDirectoryEntry[] = dirents
      .filter((d) => d.isDirectory() && (includeHidden || !d.name.startsWith('.')))
      .map((d) => ({
        name: d.name,
        path: path.join(current, d.name),
        isDirectory: true,
        hidden: d.name.startsWith('.'),
      }))
      .sort((a, b) => a.name.localeCompare(b.name))
    const parent = path.dirname(current)
    return {
      path: current,
      parentPath: parent !== current ? parent : null,
      homePath,
      entries,
    }
  }

  dispose(): void {
    for (const d of this.disposers.splice(0)) {
      try {
        d()
      } catch {
        // ignore
      }
    }
    this.logger.debug?.('harness-remote-files: host disposed')
  }
}
