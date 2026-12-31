/**
 * ConnectionRpcProtocol — lightweight host<->client RPC over DSH's native `ctx.connection`.
 *
 * Host methods mount under `/api/<channel>/<method>` via `ctx.connection.fetch.register`;
 * Client invokes them via `ctx.connection.rpc.call('/api', '<channel>/<method>', args)`.
 */

import { getContextService, type DshConnectionLike, type MeshContextLike } from './cordis'

type Methods = Record<string, (...args: any[]) => any>
type MaybePromise<T> = T | Promise<T>

export type ConnectionRpcSchema = {
  /** Host -> Client methods (reserved). */
  host: Methods
  /** Client -> Host methods. */
  client: Methods
}

type ClientMethods<T extends ConnectionRpcSchema> = T['client']

type HandlerFn<F> = F extends (...args: infer A) => infer R
  ? (...args: A) => MaybePromise<Awaited<R>>
  : never

export type ConnectionRpcHost<T extends ConnectionRpcSchema> = {
  handle<K extends keyof ClientMethods<T> & string>(
    method: K,
    fn: HandlerFn<ClientMethods<T>[K]>,
  ): () => void
  destroy(): void
}

export type ConnectionRpcClient<T extends ConnectionRpcSchema> = {
  invoke<K extends keyof ClientMethods<T> & string>(
    method: K,
    ...args: Parameters<ClientMethods<T>[K]>
  ): Promise<Awaited<ReturnType<ClientMethods<T>[K]>>>
}

function channelName(channel: string): string {
  return channel.replace(/^\/+/, '').replace(/\/+$/, '')
}

function requireConnection(ctx: MeshContextLike): DshConnectionLike {
  const conn = getContextService<DshConnectionLike>(ctx, 'connection') ?? ctx.connection
  if (!conn) {
    throw new Error('ConnectionRpcProtocol: ctx.connection is unavailable')
  }
  return conn
}

export class ConnectionRpcProtocol<T extends ConnectionRpcSchema> {
  constructor(readonly channel: string) {}

  endpoint(method: string): string {
    return `${channelName(this.channel)}/${method}`
  }

  path(method: string): string {
    return `/api/${this.endpoint(method)}`
  }

  host(ctx: MeshContextLike): ConnectionRpcHost<T> {
    const conn = requireConnection(ctx)
    if (!conn.fetch || typeof conn.fetch.register !== 'function') {
      throw new Error('ConnectionRpcProtocol: ctx.connection.fetch.register is unavailable')
    }
    const fetchRegistry = conn.fetch
    const disposers: Array<() => void> = []

    return {
      handle: (method, fn) => {
        const routePath = this.path(method)
        const dispose = fetchRegistry.register({
          path: routePath,
          methods: ['POST'],
          requestBody: 'buffered',
          fetch: async (request: Request) => {
            let body: unknown
            try {
              body = await request.json()
            } catch {
              return new Response('body is not JSON', { status: 400 })
            }

            const rec = body && typeof body === 'object' && !Array.isArray(body)
              ? (body as Record<string, unknown>)
              : null
            const enveloped = rec?.type === 'client-request'
            const rpcId = enveloped ? rec?.rpcId : undefined
            const payload = enveloped ? rec?.payload : body
            const args = Array.isArray(payload) ? payload : []

            try {
              const value = await Reflect.apply(fn, undefined, args)
              if (enveloped) {
                return Response.json({
                  type: 'server-response',
                  rpcId,
                  result: { ok: true, value },
                })
              }
              return Response.json(value)
            } catch (error) {
              const message = error instanceof Error ? error.message : String(error)
              const code =
                typeof (error as { code?: unknown })?.code === 'string'
                  ? (error as { code: string }).code
                  : 'internal'
              if (enveloped) {
                return Response.json({
                  type: 'server-response',
                  rpcId,
                  result: {
                    ok: false,
                    error: { code, message, details: {} },
                  },
                })
              }
              return Response.json({ error: message, code }, { status: 500 })
            }
          },
        })
        disposers.push(dispose)
        return () => {
          const idx = disposers.indexOf(dispose)
          if (idx >= 0) disposers.splice(idx, 1)
          dispose()
        }
      },
      destroy() {
        for (const dispose of disposers.splice(0)) {
          dispose()
        }
      },
    }
  }

  client(ctx: MeshContextLike): ConnectionRpcClient<T> {
    const conn = requireConnection(ctx)
    if (!conn.rpc || typeof conn.rpc.call !== 'function') {
      throw new Error('ConnectionRpcProtocol: ctx.connection.rpc.call is unavailable')
    }
    const rpcClient = conn.rpc
    const endpointOf = (method: string) => this.endpoint(method)

    return {
      async invoke<K extends keyof ClientMethods<T> & string>(
        method: K,
        ...args: Parameters<ClientMethods<T>[K]>
      ): Promise<Awaited<ReturnType<ClientMethods<T>[K]>>> {
        const result = await rpcClient.call<Awaited<ReturnType<ClientMethods<T>[K]>>>(
          '/api',
          endpointOf(method),
          args,
        )
        if (!result.ok) {
          throw Object.assign(new Error(result.error.message), {
            code: result.error.code,
            details: result.error.details,
          })
        }
        return result.value
      },
    }
  }
}
