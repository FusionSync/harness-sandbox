import type { RequestExecutor } from '../client.js';
import type {
  CreateInstanceRequest,
  HeartbeatHostRequest,
  HostInfo,
  Instance,
  ListInstancesFilter,
  OkResponse,
  RegisterHostRequest,
  RequestOptions,
} from '../types.js';

export class InstancesResource {
  constructor(private readonly client: RequestExecutor) {}

  /** GET /v1/instances */
  async list(filter?: ListInstancesFilter, options?: RequestOptions): Promise<Instance[]> {
    const res = await this.client.request<{ instances?: Instance[] }>('/v1/instances', {
      query: {
        phase: filter?.phase,
        provider: filter?.provider,
        owner_id: filter?.ownerId,
      },
      options,
    });
    return res.instances ?? [];
  }

  /** POST /v1/instances */
  create(input: CreateInstanceRequest = {}, options?: RequestOptions): Promise<Instance> {
    return this.client.request<Instance>('/v1/instances', {
      method: 'POST',
      body: input,
      options,
    });
  }

  /** GET /v1/instances/:id */
  get(id: string, options?: RequestOptions): Promise<Instance> {
    return this.client.request<Instance>(`/v1/instances/${encodeURIComponent(id)}`, { options });
  }

  /** DELETE /v1/instances/:id */
  delete(id: string, options?: RequestOptions): Promise<OkResponse> {
    return this.client.request<OkResponse>(`/v1/instances/${encodeURIComponent(id)}`, {
      method: 'DELETE',
      options,
    });
  }

  /** POST /v1/instances/:id/start */
  start(id: string, options?: RequestOptions): Promise<Instance> {
    return this.client.request<Instance>(`/v1/instances/${encodeURIComponent(id)}/start`, {
      method: 'POST',
      options,
    });
  }

  /** POST /v1/instances/:id/suspend */
  suspend(id: string, options?: RequestOptions): Promise<Instance> {
    return this.client.request<Instance>(`/v1/instances/${encodeURIComponent(id)}/suspend`, {
      method: 'POST',
      options,
    });
  }

  /** POST /v1/instances/:id/stop */
  stop(id: string, options?: RequestOptions): Promise<Instance> {
    return this.client.request<Instance>(`/v1/instances/${encodeURIComponent(id)}/stop`, {
      method: 'POST',
      options,
    });
  }

  /** Build the full data-plane proxy URL for an instance sub-path. */
  proxyUrl(id: string, path = ''): string {
    const encodedId = encodeURIComponent(id);
    const cleaned = path.replace(/^\/+/, '');
    if (!cleaned) {
      return `${this.client.baseUrl}/v1/instances/${encodedId}/proxy/`;
    }
    return `${this.client.baseUrl}/v1/instances/${encodedId}/proxy/${cleaned}`;
  }

  /** GET /v1/hosts */
  async listHosts(options?: RequestOptions): Promise<HostInfo[]> {
    const res = await this.client.request<{ hosts?: HostInfo[] }>('/v1/hosts', { options });
    return res.hosts ?? [];
  }

  /** POST /v1/hosts/register */
  registerHost(input: RegisterHostRequest, options?: RequestOptions): Promise<HostInfo> {
    return this.client.request<HostInfo>('/v1/hosts/register', {
      method: 'POST',
      body: input,
      options,
    });
  }

  /** POST /v1/hosts/heartbeat */
  heartbeatHost(input: HeartbeatHostRequest, options?: RequestOptions): Promise<HostInfo> {
    return this.client.request<HostInfo>('/v1/hosts/heartbeat', {
      method: 'POST',
      body: input,
      options,
    });
  }
}
