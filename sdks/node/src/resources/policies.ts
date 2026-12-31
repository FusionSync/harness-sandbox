import type { RequestExecutor } from '../client.js';
import type {
  CreatePolicyRequest,
  IssuePolicyTicketRequest,
  ListPoliciesFilter,
  OkResponse,
  PolicyDomainCapabilities,
  PolicyRule,
  PolicyTicket,
  RegisterCapabilityRequest,
  RequestOptions,
  UpdatePolicyRequest,
} from '../types.js';

function serializeNullableTimestamp(
  value: string | Date | null | undefined,
): string | null | undefined {
  if (value === undefined || value === null) {
    return value;
  }
  return value instanceof Date ? value.toISOString() : value;
}

export class PoliciesResource {
  constructor(private readonly client: RequestExecutor) {}

  /** GET /v1/policies */
  async list(filter?: ListPoliciesFilter, options?: RequestOptions): Promise<PolicyRule[]> {
    const res = await this.client.request<{ policies?: PolicyRule[] }>('/v1/policies', {
      query: {
        domain: filter?.domain,
        source: filter?.source,
        subject_id: filter?.subjectId,
        resource_type: filter?.resourceType,
        resource_id: filter?.resourceId,
      },
      options,
    });
    return res.policies ?? [];
  }

  /** POST /v1/policies — idempotently create or upsert a policy rule by 7-column key. */
  create(input: CreatePolicyRequest, options?: RequestOptions): Promise<PolicyRule> {
    const body = {
      ...input,
      expiresAt: serializeNullableTimestamp(input.expiresAt),
    };
    return this.client.request<PolicyRule>('/v1/policies', {
      method: 'POST',
      body,
      options,
    });
  }

  /** PATCH /v1/policies/:id — update a policy rule by UUID. */
  update(
    id: string,
    input: UpdatePolicyRequest,
    options?: RequestOptions,
  ): Promise<PolicyRule> {
    const body: Record<string, unknown> = {};
    if (input.source !== undefined) body.source = input.source;
    if (input.domain !== undefined) body.domain = input.domain;
    if (input.subjectType !== undefined) body.subjectType = input.subjectType;
    if (input.subjectId !== undefined) body.subjectId = input.subjectId;
    if (input.resourceType !== undefined) body.resourceType = input.resourceType;
    if (input.resourceId !== undefined) body.resourceId = input.resourceId;
    if (input.action !== undefined) body.action = input.action;
    if (input.effect !== undefined) body.effect = input.effect;
    if (input.conditions !== undefined) body.conditions = input.conditions;
    if (input.expiresAt !== undefined) {
      body.expiresAt = serializeNullableTimestamp(input.expiresAt);
    }
    if (input.extra !== undefined) body.extra = input.extra;

    return this.client.request<PolicyRule>(`/v1/policies/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body,
      options,
    });
  }

  /** DELETE /v1/policies/:id */
  delete(id: string, options?: RequestOptions): Promise<OkResponse> {
    return this.client.request<OkResponse>(`/v1/policies/${encodeURIComponent(id)}`, {
      method: 'DELETE',
      options,
    });
  }

  /** GET /v1/policy/capabilities */
  async listCapabilities(options?: RequestOptions): Promise<PolicyDomainCapabilities[]> {
    const res = await this.client.request<{ domains?: PolicyDomainCapabilities[] }>(
      '/v1/policy/capabilities',
      { options },
    );
    return res.domains ?? [];
  }

  /** POST /v1/policy/capabilities */
  registerCapability(
    input: RegisterCapabilityRequest,
    options?: RequestOptions,
  ): Promise<PolicyDomainCapabilities> {
    return this.client.request<PolicyDomainCapabilities>('/v1/policy/capabilities', {
      method: 'POST',
      body: input,
      options,
    });
  }

  /** POST /v1/policy/ticket */
  issueTicket(input: IssuePolicyTicketRequest, options?: RequestOptions): Promise<PolicyTicket> {
    return this.client.request<PolicyTicket>('/v1/policy/ticket', {
      method: 'POST',
      body: input,
      options,
    });
  }
}
