import type { RequestExecutor } from '../client.js';
import type {
  ExchangePairingRequest,
  ListNodesFilter,
  Node,
  PairExchangeResponse,
  PairingCode,
  RequestOptions,
  StartPairingRequest,
  UpdateNodeRequest,
} from '../types.js';

export class NodesResource {
  constructor(private readonly client: RequestExecutor) {}

  /** GET /v1/nodes */
  async list(filter?: ListNodesFilter, options?: RequestOptions): Promise<Node[]> {
    const ids = Array.isArray(filter?.ids) ? filter.ids.join(',') : filter?.ids;
    const res = await this.client.request<{ nodes?: Node[] }>('/v1/nodes', {
      query: {
        status: filter?.status,
        ids,
        owner_id: filter?.ownerId,
      },
      options,
    });
    return res.nodes ?? [];
  }

  /** GET /v1/nodes/:id */
  get(id: string, options?: RequestOptions): Promise<Node> {
    return this.client.request<Node>(`/v1/nodes/${encodeURIComponent(id)}`, { options });
  }

  /** PATCH /v1/nodes/:id */
  update(id: string, input: UpdateNodeRequest, options?: RequestOptions): Promise<Node> {
    return this.client.request<Node>(`/v1/nodes/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: input,
      options,
    });
  }

  /** POST /v1/nodes/:id/archive */
  archive(id: string, options?: RequestOptions): Promise<Node> {
    return this.client.request<Node>(`/v1/nodes/${encodeURIComponent(id)}/archive`, {
      method: 'POST',
      options,
    });
  }

  /** POST /v1/pair/start */
  startPairing(input?: StartPairingRequest, options?: RequestOptions): Promise<PairingCode> {
    return this.client.request<PairingCode>('/v1/pair/start', {
      method: 'POST',
      body: input ?? {},
      options,
    });
  }

  /** POST /v1/pair/exchange */
  exchangePairing(
    input: ExchangePairingRequest,
    options?: RequestOptions,
  ): Promise<PairExchangeResponse> {
    return this.client.request<PairExchangeResponse>('/v1/pair/exchange', {
      method: 'POST',
      body: input,
      auth: false,
      options,
    });
  }
}
