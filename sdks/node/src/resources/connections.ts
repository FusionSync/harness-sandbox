import type { RequestExecutor } from '../client.js';
import type {
  ConnectionListResponse,
  ConnectionRecord,
  ListConnectionsFilter,
  ReportConnectionRequest,
  RequestOptions,
} from '../types.js';

function normalizeTimestamp(value?: string | Date): string | undefined {
  if (value === undefined) {
    return undefined;
  }
  return value instanceof Date ? value.toISOString() : value;
}

export class ConnectionsResource {
  constructor(private readonly client: RequestExecutor) {}

  /** GET /v1/connections */
  async list(
    filter?: ListConnectionsFilter,
    options?: RequestOptions,
  ): Promise<ConnectionListResponse> {
    const res = await this.client.request<{
      connections?: ConnectionRecord[];
      total?: number;
    }>('/v1/connections', {
      query: {
        status: filter?.status,
        path_kind: filter?.pathKind,
        node_id: filter?.nodeId,
        from: filter?.from,
        to: filter?.to,
        limit: filter?.limit,
        offset: filter?.offset,
      },
      options,
    });
    return {
      connections: res.connections ?? [],
      total: res.total ?? 0,
    };
  }

  /** POST /v1/connections/report */
  report(input: ReportConnectionRequest, options?: RequestOptions): Promise<ConnectionRecord> {
    const payload = {
      ...input,
      startedAt: normalizeTimestamp(input.startedAt),
      endedAt: normalizeTimestamp(input.endedAt),
    };
    return this.client.request<ConnectionRecord>('/v1/connections/report', {
      method: 'POST',
      body: payload,
      options,
    });
  }
}
