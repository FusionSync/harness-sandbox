import { getCurrentLocale } from './i18n';
import type {
  ApiErrorBody,
  AuthTokenResponse,
  CapabilityDefinition,
  ConnectionRecordView,
  DomainCapabilities,
  HostView,
  InstanceDesiredState,
  InstanceProvider,
  InstanceSpec,
  InstanceView,
  NodeStatus,
  NodeView,
  PairingCodeResponse,
  PathKind,
  PlatformRole,
  PolicyEffect,
  PolicyResourceType,
  PolicyRuleView,
  PolicySource,
  PolicySubjectType,
  RelayAuthConfig,
  RelayKind,
  RelayView,
  SetupStatusResponse,
  UserStatus,
  UserView,
} from './types';

const TOKEN_STORAGE_KEY = 'harness_console_token';

export class ApiError extends Error {
  status: number;
  code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

export function getStoredToken(): string | null {
  try {
    return window.localStorage.getItem(TOKEN_STORAGE_KEY);
  } catch {
    return null;
  }
}

export function setStoredToken(token: string | null): void {
  try {
    if (token) {
      window.localStorage.setItem(TOKEN_STORAGE_KEY, token);
    } else {
      window.localStorage.removeItem(TOKEN_STORAGE_KEY);
    }
  } catch {
    // Ignore storage quota or private browsing errors.
  }
}

type UnauthorizedHandler = () => void;
let onUnauthorized: UnauthorizedHandler | null = null;

export function setUnauthorizedHandler(fn: UnauthorizedHandler | null): void {
  onUnauthorized = fn;
}

async function request<T>(
  path: string,
  options: {
    method?: string;
    body?: unknown;
    auth?: boolean;
  } = {},
): Promise<T> {
  const { method = 'GET', body, auth = true } = options;
  const headers: Record<string, string> = {
    'Accept-Language': getCurrentLocale(),
  };
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
  }
  if (auth) {
    const token = getStoredToken();
    if (token) {
      headers.Authorization = `Bearer ${token}`;
    }
  }

  const res = await fetch(path, {
    method,
    headers,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });

  if (res.status === 401 && auth && onUnauthorized) {
    onUnauthorized();
  }

  const text = await res.text();
  let parsed: unknown = null;
  if (text) {
    try {
      parsed = JSON.parse(text);
    } catch {
      parsed = null;
    }
  }

  if (!res.ok) {
    const errBody = (parsed && typeof parsed === 'object' ? parsed : {}) as ApiErrorBody;
    throw new ApiError(
      res.status,
      errBody.code || `http_${res.status}`,
      errBody.message || res.statusText || 'Request failed',
    );
  }

  return parsed as T;
}

function buildQuery(params: Record<string, string | number | boolean | undefined | null>): string {
  const sp = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && String(v).trim() !== '') {
      sp.set(k, String(v));
    }
  }
  const qs = sp.toString();
  return qs ? `?${qs}` : '';
}

export const api = {
  // 1. Auth
  getSetupStatus(): Promise<SetupStatusResponse> {
    return request<SetupStatusResponse>('/v1/auth/setup-status', { auth: false });
  },

  setupAdmin(input: {
    username: string;
    password: string;
    displayName?: string;
  }): Promise<AuthTokenResponse> {
    return request<AuthTokenResponse>('/v1/auth/setup', {
      method: 'POST',
      body: input,
      auth: false,
    });
  },

  login(input: { username: string; password: string }): Promise<AuthTokenResponse> {
    return request<AuthTokenResponse>('/v1/auth/login', {
      method: 'POST',
      body: input,
      auth: false,
    });
  },

  getMe(): Promise<UserView> {
    return request<UserView>('/v1/auth/me');
  },

  changePassword(input: { oldPassword: string; newPassword: string }): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>('/v1/auth/password', {
      method: 'PUT',
      body: input,
    });
  },

  // 2. Users
  async listUsers(filter?: {
    status?: string;
    auth_provider?: string;
    q?: string;
  }): Promise<UserView[]> {
    const qs = buildQuery({
      status: filter?.status,
      auth_provider: filter?.auth_provider,
      q: filter?.q,
    });
    const res = await request<{ users: UserView[] }>(`/v1/users${qs}`);
    return res.users ?? [];
  },

  createUser(input: {
    username: string;
    password: string;
    displayName?: string;
    platformRole?: PlatformRole;
  }): Promise<UserView> {
    return request<UserView>('/v1/users', {
      method: 'POST',
      body: input,
    });
  },

  updateUser(
    id: string,
    input: {
      displayName?: string;
      platformRole?: PlatformRole;
      status?: UserStatus;
    },
  ): Promise<UserView> {
    return request<UserView>(`/v1/users/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: input,
    });
  },

  resetUserPassword(id: string, newPassword: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/v1/users/${encodeURIComponent(id)}/reset-password`, {
      method: 'POST',
      body: { newPassword },
    });
  },

  // 3. Nodes & Pairing
  startPairing(ttlSeconds?: number): Promise<PairingCodeResponse> {
    return request<PairingCodeResponse>('/v1/pair/start', {
      method: 'POST',
      body: ttlSeconds ? { ttlSeconds } : {},
    });
  },

  async listNodes(filter?: { status?: NodeStatus; owner_id?: string }): Promise<NodeView[]> {
    const qs = buildQuery({
      status: filter?.status,
      owner_id: filter?.owner_id,
    });
    const res = await request<{ nodes: NodeView[] }>(`/v1/nodes${qs}`);
    return res.nodes ?? [];
  },

  getNode(id: string): Promise<NodeView> {
    return request<NodeView>(`/v1/nodes/${encodeURIComponent(id)}`);
  },

  updateNode(
    id: string,
    input: { displayName?: string; capabilities?: string[]; extra?: Record<string, unknown> },
  ): Promise<NodeView> {
    return request<NodeView>(`/v1/nodes/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: input,
    });
  },

  archiveNode(id: string): Promise<NodeView> {
    return request<NodeView>(`/v1/nodes/${encodeURIComponent(id)}/archive`, {
      method: 'POST',
    });
  },

  // 4. Relays
  async listRelays(filter?: {
    kind?: RelayKind;
    region?: string;
    enabled?: boolean;
  }): Promise<RelayView[]> {
    const qs = buildQuery({
      kind: filter?.kind,
      region: filter?.region,
      enabled: filter?.enabled,
    });
    const res = await request<{ relays: RelayView[] }>(`/v1/relays${qs}`);
    return res.relays ?? [];
  },

  createRelay(input: {
    name: string;
    kind: RelayKind;
    endpoint: string;
    region?: string;
    authConfig?: RelayAuthConfig;
    weight?: number;
    enabled?: boolean;
  }): Promise<RelayView> {
    return request<RelayView>('/v1/relays', {
      method: 'POST',
      body: input,
    });
  },

  updateRelay(
    id: string,
    input: {
      name?: string;
      kind?: RelayKind;
      endpoint?: string;
      region?: string;
      authConfig?: RelayAuthConfig;
      weight?: number;
      enabled?: boolean;
    },
  ): Promise<RelayView> {
    return request<RelayView>(`/v1/relays/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: input,
    });
  },

  deleteRelay(id: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/v1/relays/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },

  // 5. Connections
  async listConnections(filter?: {
    status?: string;
    path_kind?: PathKind;
    node_id?: string;
    limit?: number;
    offset?: number;
  }): Promise<{ connections: ConnectionRecordView[]; total: number }> {
    const qs = buildQuery({
      status: filter?.status,
      path_kind: filter?.path_kind,
      node_id: filter?.node_id,
      limit: filter?.limit,
      offset: filter?.offset,
    });
    const res = await request<{ connections: ConnectionRecordView[]; total: number }>(
      `/v1/connections${qs}`,
    );
    return {
      connections: res.connections ?? [],
      total: res.total ?? 0,
    };
  },

  // 6. Instances & Hosts
  async listInstances(filter?: {
    phase?: string;
    provider?: string;
    owner_id?: string;
  }): Promise<InstanceView[]> {
    const qs = buildQuery({
      phase: filter?.phase,
      provider: filter?.provider,
      owner_id: filter?.owner_id,
    });
    const res = await request<{ instances: InstanceView[] }>(`/v1/instances${qs}`);
    return res.instances ?? [];
  },

  createInstance(input: {
    ownerId?: string;
    nodeId?: string;
    provider?: InstanceProvider;
    desiredState?: InstanceDesiredState;
    spec: InstanceSpec;
    startNow?: boolean;
  }): Promise<InstanceView> {
    return request<InstanceView>('/v1/instances', {
      method: 'POST',
      body: input,
    });
  },

  deleteInstance(id: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/v1/instances/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },

  startInstance(id: string): Promise<InstanceView> {
    return request<InstanceView>(`/v1/instances/${encodeURIComponent(id)}/start`, {
      method: 'POST',
    });
  },

  suspendInstance(id: string): Promise<InstanceView> {
    return request<InstanceView>(`/v1/instances/${encodeURIComponent(id)}/suspend`, {
      method: 'POST',
    });
  },

  stopInstance(id: string): Promise<InstanceView> {
    return request<InstanceView>(`/v1/instances/${encodeURIComponent(id)}/stop`, {
      method: 'POST',
    });
  },

  async listHosts(): Promise<HostView[]> {
    const res = await request<{ hosts: HostView[] }>('/v1/hosts');
    return res.hosts ?? [];
  },

  // 7. Policies & Capabilities
  async listPolicies(filter?: {
    domain?: string;
    source?: string;
    subject_id?: string;
    resource_type?: string;
    resource_id?: string;
  }): Promise<PolicyRuleView[]> {
    const qs = buildQuery({
      domain: filter?.domain,
      source: filter?.source,
      subject_id: filter?.subject_id,
      resource_type: filter?.resource_type,
      resource_id: filter?.resource_id,
    });
    const res = await request<{ policies: PolicyRuleView[] }>(`/v1/policies${qs}`);
    return res.policies ?? [];
  },

  upsertPolicy(input: {
    source?: PolicySource;
    domain: string;
    subjectType: PolicySubjectType;
    subjectId: string;
    resourceType: PolicyResourceType;
    resourceId: string;
    action: string;
    effect: PolicyEffect;
    conditions?: Record<string, unknown>;
    expiresAt?: string | null;
    extra?: Record<string, unknown>;
  }): Promise<PolicyRuleView> {
    return request<PolicyRuleView>('/v1/policies', {
      method: 'POST',
      body: input,
    });
  },

  updatePolicy(
    id: string,
    input: {
      source?: PolicySource;
      domain?: string;
      subjectType?: PolicySubjectType;
      subjectId?: string;
      resourceType?: PolicyResourceType;
      resourceId?: string;
      action?: string;
      effect?: PolicyEffect;
      conditions?: Record<string, unknown>;
      expiresAt?: string | null;
      extra?: Record<string, unknown>;
    },
  ): Promise<PolicyRuleView> {
    return request<PolicyRuleView>(`/v1/policies/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: input,
    });
  },

  deletePolicy(id: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/v1/policies/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },

  async listCapabilities(): Promise<DomainCapabilities[]> {
    const res = await request<{ domains: DomainCapabilities[] }>('/v1/policy/capabilities');
    return res.domains ?? [];
  },

  registerCapabilities(input: {
    domain: string;
    description?: string;
    capabilities: CapabilityDefinition[];
  }): Promise<DomainCapabilities> {
    return request<DomainCapabilities>('/v1/policy/capabilities', {
      method: 'POST',
      body: input,
    });
  },
};
