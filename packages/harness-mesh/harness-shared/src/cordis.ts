/**
 * Neutral structural interfaces matching @deepseek-ai/cordis and @deepseek-ai/dsh 0.2.x
 * runtime services without hard-requiring private or external DI packages.
 */

import type http from 'node:http'
import type { Duplex } from 'node:stream'

export interface MeshLogger {
  info(message: string, meta?: unknown): void
  warn(message: string, meta?: unknown): void
  error(message: string, meta?: unknown): void
  debug?(message: string, meta?: unknown): void
}

export const NOOP_LOGGER: MeshLogger = {
  info: () => {},
  warn: () => {},
  error: () => {},
  debug: () => {},
}

export type Disposer = () => void

export interface ConnectionRpcResultOk<V> {
  readonly ok: true
  readonly value: V
}

export interface ConnectionRpcResultErr {
  readonly ok: false
  readonly error: {
    readonly code: string
    readonly message: string
    readonly details?: unknown
  }
}

export type ConnectionRpcResult<V> = ConnectionRpcResultOk<V> | ConnectionRpcResultErr

export interface ConnectionFetchRoute {
  readonly path: string
  readonly methods: readonly string[]
  readonly requestBody: 'buffered' | 'streaming'
  readonly fetch: (request: Request) => Promise<Response> | Response
}

export interface DshConnectionLike {
  authenticatedUrl?(baseUrl: string): string
  admit?(request: { headers: Record<string, string | string[] | undefined> }): { peer: unknown } | { rejection: number }
  requestRejection?(request: { headers: Record<string, string | string[] | undefined> }): number | undefined
  readonly fetch?: {
    register(route: ConnectionFetchRoute): Disposer
  }
  readonly rpc?: {
    call<V = unknown>(
      channel: string,
      endpoint: string,
      payload: unknown,
      signal?: AbortSignal,
    ): Promise<ConnectionRpcResult<V>>
  }
}

export interface DshWebRoute {
  readonly kind: 'exact' | 'prefix'
  readonly path: string
  readonly handler: (req: http.IncomingMessage, res: http.ServerResponse) => void | Promise<void>
}

export interface DshUpgradeRoute {
  readonly path: string
  readonly handler: (req: http.IncomingMessage, socket: Duplex, head: Buffer) => void | Promise<void>
}

export interface DshWebServerLike {
  readonly host: string
  readonly port?: number
  readonly protocol: 'http:' | 'https:'
  getOrigin(): string
  register?(route: DshWebRoute): Disposer
  registerUpgrade?(route: DshUpgradeRoute): Disposer
  readonly upgrades?: Map<string, DshUpgradeRoute>
  readonly prefixes?: Map<string, unknown>
  match?(pathname: string): unknown
}

export interface DshSlotsLike {
  register(descriptor: Record<string, unknown>, component: unknown): Disposer
  inject?(slotName: string, factory: () => Disposer): Disposer
}

export interface DshLocaleLike {
  register?(namespace: string, dictionary: Record<string, Record<string, string>>): Disposer
  bind?(namespace: string): (key: string) => string
  getSnapshot?(): { active?: string }
}

export interface DshKvTableLike<K, V> {
  entries(): Iterable<[K, V]>
  get?(key: K): V | undefined
  put(key: K, value: V): Promise<void> | void
  delete(key: K): Promise<boolean> | boolean
}

export interface DshStorageDomainInstanceLike<K = string, V = unknown> {
  table(name: string): DshKvTableLike<K, V>
  close(): Promise<void>
}

export interface DshStorageDomainLike {
  open(spec: unknown): Promise<DshStorageDomainInstanceLike>
}

export interface DshSessionHeaderLike {
  parentSession?: unknown
  cwd?: unknown
}

export interface DshSessionLike {
  id?: unknown
  header?: DshSessionHeaderLike
}

export interface DshAgentLike {
  id?: unknown
  status?: unknown
  session?: DshSessionLike
}

export interface MeshContextLike {
  readonly logger?: MeshLogger
  readonly connection?: DshConnectionLike
  readonly webServer?: DshWebServerLike
  readonly slots?: DshSlotsLike
  readonly locale?: DshLocaleLike
  get?(name: string): unknown
  provide?(name: string, service: unknown): Disposer | void
  on?(event: string, listener: (...args: any[]) => any, options?: { global?: boolean }): Disposer
  emit?(event: string, ...args: any[]): void
  effect?(fn: () => Disposer | void): Disposer | void
  inject?(deps: readonly string[], callback: (scope: MeshContextLike) => Disposer | void): { dispose(): void }
  [key: string]: unknown
}

export function resolveContextLogger(ctx: MeshContextLike | undefined): MeshLogger {
  const logger = ctx?.logger
  if (
    logger
    && typeof logger.info === 'function'
    && typeof logger.warn === 'function'
    && typeof logger.error === 'function'
  ) {
    return logger
  }
  return NOOP_LOGGER
}

export function getContextService<T>(ctx: MeshContextLike | undefined, name: string): T | undefined {
  if (!ctx) return undefined
  if (typeof ctx.get === 'function') {
    const val = ctx.get(name)
    if (val !== undefined) return val as T
  }
  return ctx[name] as T | undefined
}
