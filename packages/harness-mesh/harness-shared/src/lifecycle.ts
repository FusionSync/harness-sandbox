/**
 * Neutral sign-in gate (`whenSignedIn`) for L1 host and client plugins.
 * Watches `ctx.meshAccount` and `mesh/account-changed`: mounts the effect when a
 * principal is present, disposes on sign-out, and re-mounts cleanly on account switch.
 */

import {
  MeshEvents,
  MeshServices,
  type Effect,
  type MeshAccountProvider,
  type MeshPrincipal,
} from './contracts'
import { getContextService, type MeshContextLike } from './cordis'

function principalKey(principal: MeshPrincipal | null | undefined): string | null {
  if (!principal) return null
  const tenant = typeof principal.tenantId === 'string' ? principal.tenantId.trim() : ''
  const user = typeof principal.userId === 'string' ? principal.userId.trim() : ''
  if (!tenant && !user) return null
  return `${tenant}:${user}`
}

export function whenSignedIn(ctx: unknown, mount: () => Effect): Effect {
  const context = ctx as MeshContextLike | undefined
  let disposed = false
  let currentKey: string | null = null
  let activeEffect: Effect | null = null

  const teardownActive = () => {
    const fn = activeEffect
    activeEffect = null
    currentKey = null
    if (fn) {
      try {
        fn()
      } catch {
        // ignore disposer error
      }
    }
  }

  const reconcile = (principal: MeshPrincipal | null | undefined) => {
    if (disposed) return
    const nextKey = principalKey(principal)
    if (nextKey === currentKey) return
    teardownActive()
    if (!nextKey) return
    currentKey = nextKey
    try {
      const cleanup = mount()
      if (disposed) {
        cleanup?.()
      } else {
        activeEffect = typeof cleanup === 'function' ? cleanup : null
      }
    } catch (err) {
      currentKey = null
      throw err
    }
  }

  const account = getContextService<MeshAccountProvider>(context, MeshServices.account)
  if (account) {
    reconcile(account.current())
    void account.ready
      .then(() => {
        if (!disposed) {
          reconcile(account.current())
        }
      })
      .catch(() => undefined)
  }

  const offAccountChanged = context?.on?.(
    MeshEvents.accountChanged,
    (nextPrincipal: MeshPrincipal | null) => {
      reconcile(nextPrincipal)
    },
    { global: true },
  )

  return () => {
    if (disposed) return
    disposed = true
    offAccountChanged?.()
    teardownActive()
  }
}
