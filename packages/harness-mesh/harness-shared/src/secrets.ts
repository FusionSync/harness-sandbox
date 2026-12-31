/**
 * Reads frozen in-memory secrets populated from fd 3 by `/opt/harness/serve/bootstrap.mjs`
 * (`globalThis[Symbol.for('harness.secrets')]`). Never writes secrets to env or disk.
 */

export const HARNESS_SECRETS_SYMBOL = Symbol.for('harness.secrets')

export interface HarnessFd3Secrets {
  readonly v?: number
  readonly gatekeeperToken?: string
  readonly supervisorToken?: string
  readonly internalToken?: string
  readonly socket?: string
  readonly socketPath?: string
  readonly mode?: 'cloud_host' | 'autonomous_agent' | 'standalone_pair' | string
}

export function readHarnessSecrets(): HarnessFd3Secrets | undefined {
  const raw = (globalThis as Record<symbol, unknown>)[HARNESS_SECRETS_SYMBOL]
  if (!raw || typeof raw !== 'object') return undefined
  return raw as HarnessFd3Secrets
}

export function nonEmptySecret(value: unknown): string | undefined {
  if (typeof value !== 'string') return undefined
  const trimmed = value.trim()
  return trimmed.length > 0 ? trimmed : undefined
}

export function resolveGatekeeperToken(explicit?: string, env: NodeJS.ProcessEnv = process.env): string | undefined {
  return (
    nonEmptySecret(readHarnessSecrets()?.gatekeeperToken)
    ?? nonEmptySecret(explicit)
    ?? nonEmptySecret(env.HARNESS_GATEKEEPER_TOKEN)
  )
}

export function resolveSupervisorToken(explicit?: string, env: NodeJS.ProcessEnv = process.env): string | undefined {
  return (
    nonEmptySecret(readHarnessSecrets()?.supervisorToken)
    ?? nonEmptySecret(explicit)
    ?? nonEmptySecret(env.HARNESS_SUPERVISOR_TOKEN)
  )
}

export function resolveInternalToken(explicit?: string, env: NodeJS.ProcessEnv = process.env): string | undefined {
  return (
    nonEmptySecret(readHarnessSecrets()?.internalToken)
    ?? nonEmptySecret(explicit)
    ?? nonEmptySecret(env.HARNESS_INTERNAL_TOKEN)
    ?? nonEmptySecret(env.DSH_INTERNAL_PLUGIN_TOKEN)
  )
}

export function resolveGatekeeperSocketPath(explicit?: string, env: NodeJS.ProcessEnv = process.env): string | undefined {
  const secrets = readHarnessSecrets()
  return (
    nonEmptySecret(secrets?.socket ?? secrets?.socketPath)
    ?? nonEmptySecret(explicit)
    ?? nonEmptySecret(env.HARNESS_GATEKEEPER_SOCKET)
  )
}

export function resolveHarnessMode(explicit?: string, env: NodeJS.ProcessEnv = process.env): string | undefined {
  return (
    nonEmptySecret(readHarnessSecrets()?.mode)
    ?? nonEmptySecret(explicit)
    ?? nonEmptySecret(env.HARNESS_MODE)
  )
}
