import { ConnectionRpcProtocol } from '../../../harness-shared/src/client'
import type {
  MeshConnectResult,
  MeshDirectorySnapshot,
  MeshPathKind,
} from '../host/types'

export type HarnessDeviceNetRpcSchema = {
  host: {}
  client: {
    listDevices(): MeshDirectorySnapshot
    refreshDevices(): MeshDirectorySnapshot
    connect(deviceNetIdOrTerminalId: string): MeshConnectResult
    disconnect(deviceNetIdOrTerminalId: string): { deviceNetId: string; state: string }
    ping(deviceNetIdOrTerminalId: string): { deviceNetId: string; pathKind: MeshPathKind; rttMs: number }
    getLocalRemoteAccess(): boolean
    setLocalRemoteAccess(enabled: boolean): { enabled: boolean }
    renameDevice(terminalId: string, displayName: string): { terminalId: string; displayName: string }
  }
}

export const HarnessDeviceNetRpc = new ConnectionRpcProtocol<HarnessDeviceNetRpcSchema>('/harness-devicenet')
