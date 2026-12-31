/**
 * Shared RPC schema between harness-account host and client.
 */

import {
  ConnectionRpcProtocol,
  type MeshPrincipal,
} from '../../harness-shared/src/client'

export interface MeshAccountSnapshot {
  readonly signedIn: boolean
  readonly controlPlaneUrl: string
  readonly principal: MeshPrincipal | null
  readonly source: 'none' | 'static' | 'headless' | 'pairing'
}

export type HarnessAccountRpcSchema = {
  host: {}
  client: {
    getState(): MeshAccountSnapshot
    configureStatic(params: {
      controlPlaneUrl: string
      accessToken: string
      principal: MeshPrincipal
    }): MeshAccountSnapshot
    pairWithCode(params: {
      controlPlaneUrl: string
      code: string
      nodeId?: string
      ttlSeconds?: number
    }): MeshAccountSnapshot
    startPairing(params?: { ttlSeconds?: number }): { code: string; expiresAt: string }
    signOut(): MeshAccountSnapshot
  }
}

export const HarnessAccountRpc = new ConnectionRpcProtocol<HarnessAccountRpcSchema>('/harness-account')
