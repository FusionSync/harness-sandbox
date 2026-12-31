/**
 * harness-headless-control — Neutral L1 Headless Control Kernel.
 *
 * Provides:
 * - Service `ctx.harnessSessionContext` (`resolve(sessionId)` with parentSession inheritance)
 * - HTTP `/internal/control/{auth,runtime-state,drain,bootstrap,sessions/:id/bootstrap}`
 * - Events `harness/credentials-injected` & `harness/session-bootstrapped`
 * - Neutral `present_files` tool
 */

import {
  MeshServices,
  bindSessionLineageTracking,
  getContextService,
  resolveContextLogger,
  type DshWebServerLike,
  type HarnessSessionContext,
  type MeshContextLike,
  type SessionBootstrapped,
} from '../../harness-shared/src/index'
import type { HeadlessControlConfig } from './host/auth-gate'
import { registerControlRoutes } from './host/control-routes'
import { createPresentFilesTool, HARNESS_PRESENT_FILES_TOOL_NAME } from './host/present-files'
import { HeadlessRuntimeTracker } from './host/runtime-tracker'
import { HeadlessSessionStore } from './host/session-store'

export * from './host/auth-gate'
export * from './host/session-store'
export * from './host/runtime-tracker'
export * from './host/control-routes'
export * from './host/present-files'

export interface HarnessHeadlessControlService extends HarnessSessionContext {
  readonly store: HeadlessSessionStore
  readonly tracker: HeadlessRuntimeTracker
  isAdmissionPaused(): boolean
  isSessionLocked(sessionId: string): boolean
}

export const name = 'harness-headless-control'
export const provide = MeshServices.sessionContext

export function apply(ctx: MeshContextLike, config: HeadlessControlConfig = {}) {
  const logger = resolveContextLogger(ctx)
  const store = new HeadlessSessionStore({ persistFilePath: config.persistFilePath })
  const tracker = new HeadlessRuntimeTracker(ctx, store, {
    getLiveStreams: config.getLiveStreams,
  })

  const disposers: Array<() => void> = []
  disposers.push(bindSessionLineageTracking(ctx))
  disposers.push(tracker.bind())

  void store.open(ctx).catch((err) => {
    logger.warn('harness-headless-control: failed to open session store', {
      error: err instanceof Error ? err.message : String(err),
    })
  })

  const service: HarnessHeadlessControlService = {
    store,
    tracker,
    resolve(sessionId: string): SessionBootstrapped | undefined {
      const rec = store.resolve(ctx, sessionId)
      if (!rec) return undefined
      return {
        sessionId: rec.sessionId,
        mode: rec.mode,
        locked: rec.locked,
        pluginContext: rec.pluginContext,
      }
    },
    isAdmissionPaused(): boolean {
      return tracker.isDraining
    },
    isSessionLocked(sessionId: string): boolean {
      return store.resolve(ctx, sessionId)?.locked === true
    },
  }

  const disposeProvide = ctx.provide?.(MeshServices.sessionContext, service)
  if (typeof disposeProvide === 'function') {
    disposers.push(disposeProvide)
  }

  const webServer = getContextService<DshWebServerLike>(ctx, 'webServer') ?? ctx.webServer
  if (webServer) {
    disposers.push(registerControlRoutes(ctx, webServer, store, tracker, config))
  }

  // Register neutral present_files tool when DSH tools registry is present
  const tools = getContextService<{ register?(tool: unknown): () => void }>(ctx, 'tools')
  if (tools && typeof tools.register === 'function') {
    const tool = createPresentFilesTool({ cloudDriveDir: config.cloudDriveDir })
    const offTool = tools.register(tool)
    if (typeof offTool === 'function') {
      disposers.push(offTool)
    }
    logger.debug?.(`harness-headless-control: registered tool ${HARNESS_PRESENT_FILES_TOOL_NAME}`)
  }

  return () => {
    for (const dispose of disposers.splice(0)) {
      try {
        dispose()
      } catch {
        // ignore
      }
    }
    void store.close()
  }
}
