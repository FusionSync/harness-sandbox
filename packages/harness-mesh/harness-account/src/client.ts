/**
 * harness-account/client — Browser-side MeshAccountProvider synchronized with host via ConnectionRpcProtocol.
 */

import {
  MeshEvents,
  MeshServices,
  type MeshAccountProvider,
  type MeshContextLike,
  type MeshPrincipal,
} from '../../harness-shared/src/client'
import { HarnessAccountRpc, type MeshAccountSnapshot } from './rpc'

export class HarnessAccountClientService implements MeshAccountProvider {
  readonly ready: Promise<void>
  private readonly ctx: MeshContextLike
  private snapshot: MeshAccountSnapshot = {
    signedIn: false,
    controlPlaneUrl: '',
    principal: null,
    source: 'none',
  }
  private resolveReady!: () => void

  constructor(ctx: MeshContextLike) {
    this.ctx = ctx
    this.ready = new Promise<void>((resolve) => {
      this.resolveReady = resolve
    })
    void this.refresh()
      .catch(() => undefined)
      .finally(() => this.resolveReady())
  }

  current(): MeshPrincipal | null {
    return this.snapshot.principal ? { ...this.snapshot.principal } : null
  }

  async getAccessToken(): Promise<string | null> {
    // Tokens stay on host side by default; browser talks to host via ConnectionRpcProtocol.
    return null
  }

  controlPlaneUrl(): string {
    return this.snapshot.controlPlaneUrl
  }

  getSnapshot(): MeshAccountSnapshot {
    return { ...this.snapshot }
  }

  async refresh(): Promise<MeshAccountSnapshot> {
    if (!this.ctx.connection?.rpc) return this.snapshot
    const next = await HarnessAccountRpc.client(this.ctx).invoke('getState')
    this.applySnapshot(next)
    return next
  }

  async configureStatic(params: {
    controlPlaneUrl: string
    accessToken: string
    principal: MeshPrincipal
  }): Promise<MeshAccountSnapshot> {
    const next = await HarnessAccountRpc.client(this.ctx).invoke('configureStatic', params)
    this.applySnapshot(next)
    return next
  }

  async pairWithCode(params: {
    controlPlaneUrl: string
    code: string
    nodeId?: string
    ttlSeconds?: number
  }): Promise<MeshAccountSnapshot> {
    const next = await HarnessAccountRpc.client(this.ctx).invoke('pairWithCode', params)
    this.applySnapshot(next)
    return next
  }

  async startPairing(ttlSeconds?: number): Promise<{ code: string; expiresAt: string }> {
    return await HarnessAccountRpc.client(this.ctx).invoke('startPairing', { ttlSeconds })
  }

  async signOut(): Promise<MeshAccountSnapshot> {
    const next = await HarnessAccountRpc.client(this.ctx).invoke('signOut')
    this.applySnapshot(next)
    return next
  }

  private applySnapshot(next: MeshAccountSnapshot): void {
    const prevKey = this.snapshot.principal
      ? `${this.snapshot.principal.tenantId}:${this.snapshot.principal.userId}`
      : ''
    const nextKey = next.principal
      ? `${next.principal.tenantId}:${next.principal.userId}`
      : ''
    this.snapshot = next
    if (prevKey !== nextKey) {
      this.ctx.emit?.(MeshEvents.accountChanged, this.current())
    }
  }
}

export const name = 'harness-account'
export const provide = MeshServices.account

export function apply(ctx: MeshContextLike) {
  const client = new HarnessAccountClientService(ctx)
  const disposeProvide = ctx.provide?.(MeshServices.account, client)
  return () => {
    if (typeof disposeProvide === 'function') disposeProvide()
  }
}

export { HarnessAccountRpc, type MeshAccountSnapshot }
