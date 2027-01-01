/**
 * Dynamic policy capability registration for external DSH Gatekeeper plugins.
 *
 * When connected to a pure harness-control instance (e.g., running with
 * HARNESS_ENABLE_DSH_EXTENSION=false), external DSH plugins can call
 * `registerDshPolicyCapabilities(baseUrl, token)` to idempotently register
 * or upsert the `dsh` permission domain via `POST /v1/policy/capabilities`.
 */

export interface PolicyCapabilityDefinition {
  readonly action: string
  readonly label?: string
  readonly description?: string
  readonly conditions?: readonly string[]
}

export interface PolicyDomainCapabilitiesSpec {
  readonly domain: string
  readonly description?: string
  readonly capabilities: readonly PolicyCapabilityDefinition[]
}

export interface RegisterDshPolicyCapabilitiesOptions {
  readonly fetch?: typeof globalThis.fetch
  readonly description?: string
  readonly capabilities?: readonly PolicyCapabilityDefinition[]
  readonly acceptLanguage?: string
  readonly headers?: Record<string, string>
  readonly signal?: AbortSignal
}

export const DSH_POLICY_CAPABILITY_SPEC: PolicyDomainCapabilitiesSpec = {
  domain: 'dsh',
  description: 'Fine-grained DSH Gatekeeper PEP routes and workspace capabilities',
  capabilities: [
    {
      action: '*',
      label: 'Full DSH Access',
      description: 'Full DSH application access',
      conditions: ['paths', 'readonly', 'session_id'],
    },
    {
      action: 'route:api/session/*',
      label: 'Agent Session APIs',
      description: 'Access DSH agent session APIs',
      conditions: ['session_id', 'readonly'],
    },
    {
      action: 'route:terminal/*',
      label: 'Interactive Terminals',
      description: 'Open and interact with DSH PTY terminals',
      conditions: ['paths'],
    },
    {
      action: 'route:sidebar/files/read',
      label: 'Read Workspace Files',
      description: 'Read workspace files via sidebar',
      conditions: ['paths', 'readonly'],
    },
    {
      action: 'route:sidebar/files/write',
      label: 'Write Workspace Files',
      description: 'Write or modify workspace files via sidebar',
      conditions: ['paths'],
    },
    {
      action: 'route:sidebar/git',
      label: 'Workspace Git Access',
      description: 'Access sidebar Git status and operations',
      conditions: ['paths', 'readonly'],
    },
  ],
}

export async function registerDshPolicyCapabilities(
  baseUrl: string,
  token: string,
  opts: RegisterDshPolicyCapabilitiesOptions = {},
): Promise<PolicyDomainCapabilitiesSpec> {
  const normalizedBase = baseUrl.trim().replace(/\/+$/, '')
  if (!normalizedBase) {
    throw new Error('registerDshPolicyCapabilities: baseUrl is required')
  }
  const trimmedToken = token.trim()
  if (!trimmedToken) {
    throw new Error('registerDshPolicyCapabilities: bearer token is required')
  }

  const fetchImpl = opts.fetch ?? globalThis.fetch
  if (typeof fetchImpl !== 'function') {
    throw new Error('registerDshPolicyCapabilities: fetch implementation is unavailable')
  }

  const payload: PolicyDomainCapabilitiesSpec = {
    domain: DSH_POLICY_CAPABILITY_SPEC.domain,
    description: opts.description ?? DSH_POLICY_CAPABILITY_SPEC.description,
    capabilities: opts.capabilities ?? DSH_POLICY_CAPABILITY_SPEC.capabilities,
  }

  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    Authorization: `Bearer ${trimmedToken}`,
    ...(opts.acceptLanguage ? { 'Accept-Language': opts.acceptLanguage } : {}),
    ...(opts.headers ?? {}),
  }

  const res = await fetchImpl(`${normalizedBase}/v1/policy/capabilities`, {
    method: 'POST',
    headers,
    body: JSON.stringify(payload),
    signal: opts.signal,
  })

  if (!res.ok) {
    let detail = ''
    try {
      const text = await res.text()
      detail = text ? `: ${text}` : ''
    } catch {
      // ignore body read error
    }
    throw new Error(`registerDshPolicyCapabilities: POST /v1/policy/capabilities failed (${res.status})${detail}`)
  }

  return (await res.json()) as PolicyDomainCapabilitiesSpec
}
