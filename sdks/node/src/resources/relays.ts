import type { RequestExecutor } from '../client.js';
import type {
  CreateRelayRequest,
  ListRelaysFilter,
  OkResponse,
  RelayEndpoint,
  RequestOptions,
  UpdateRelayRequest,
} from '../types.js';

export class RelaysResource {
  constructor(private readonly client: RequestExecutor) {}

  /** GET /v1/relays */
  async list(filter?: ListRelaysFilter, options?: RequestOptions): Promise<RelayEndpoint[]> {
    const res = await this.client.request<{ relays?: RelayEndpoint[] }>('/v1/relays', {
      query: {
        kind: filter?.kind,
        region: filter?.region,
        enabled: filter?.enabled,
      },
      options,
    });
    return res.relays ?? [];
  }

  /** POST /v1/relays */
  create(input: CreateRelayRequest, options?: RequestOptions): Promise<RelayEndpoint> {
    return this.client.request<RelayEndpoint>('/v1/relays', {
      method: 'POST',
      body: input,
      options,
    });
  }

  /** PATCH /v1/relays/:id */
  update(
    id: string,
    input: UpdateRelayRequest,
    options?: RequestOptions,
  ): Promise<RelayEndpoint> {
    return this.client.request<RelayEndpoint>(`/v1/relays/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: input,
      options,
    });
  }

  /** DELETE /v1/relays/:id */
  delete(id: string, options?: RequestOptions): Promise<OkResponse> {
    return this.client.request<OkResponse>(`/v1/relays/${encodeURIComponent(id)}`, {
      method: 'DELETE',
      options,
    });
  }
}
