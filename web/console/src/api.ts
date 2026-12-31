export interface Owner {
  tenantId: string;
  userId: string;
}

export interface SandboxRef {
  sandboxId: string;
  pool: string;
  intent: string;
}

export type NodeKind = 'desktop' | 'byo_server' | 'cloud_sandbox' | 'agent_sandbox';
export type Presence = 'online' | 'offline' | 'suspended' | 'waking';

export interface NodeView {
  nodeId: string;
  externalId?: string;
  deviceNetId: string;
  publicKey: string;
  kind: NodeKind;
  owner: Owner;
  displayName?: string;
  hostname?: string;
  capabilities?: string[];
  labels?: Record<string, string>;
  endpoints?: string[];
  allowRemoteAccess: boolean;
  banned?: boolean;
  presence: Presence;
  bootId?: string;
  configVersion: number;
  lastSeenAt: string;
  leaseExpiresAt: string;
  sandboxRef?: SandboxRef;
}

export interface SandboxView {
  sandboxId: string;
  owner: Owner;
  desired: string;
  observed: string;
  generation: number;
  leaseEpoch: number;
  pod?: string;
  slot?: number;
  nodeId?: string;
  tunnelBase?: string;
  updatedAt: string;
}

export interface TopologyEdge {
  fromNodeId: string;
  toNodeId: string;
  kind: string;
  lastAt: string;
  count: number;
}

export interface TopologyResponse {
  nodes: NodeView[];
  edges: TopologyEdge[];
  connectedNodes?: string[];
  generatedAt: string;
}

export interface SubjectRef {
  tenantId?: string;
  type: 'user' | 'group' | 'role' | 'tenant' | 'service';
  id: string;
}

export interface ResourceSelector {
  nodeKey?: { Owner?: { TenantID?: string; UserID?: string }; NodeID?: string };
  externalId?: string;
  labels?: Record<string, string>;
}

export interface PolicyBinding {
  id: string;
  resource?: { Owner?: { TenantID?: string; UserID?: string }; NodeID?: string };
  grantee?: { TenantID?: string; UserID?: string };
  subject?: SubjectRef;
  selector?: ResourceSelector;
  preset?: string;
  role: string;
  capabilities?: string[];
  protocols?: string[];
  scopes?: string[];
  effect?: 'allow' | 'deny';
  source?: string;
  externalRef?: string;
  revision?: number;
  expiresAt?: string;
  createdAt?: string;
}

export interface BatchNodeStatusResponse {
  nodes: NodeView[];
  notFoundNodeIds?: string[];
  notFoundExternalIds?: string[];
}

export interface PolicySimulateResponse {
  allowed: boolean;
  outcome: string;
  decisionId: string;
  preset?: string;
  role?: string;
  capabilities?: string[];
  protocols?: string[];
  allowedRoots?: string[];
  allowedSessions?: string[];
  allowTerminal: boolean;
  matchedRule?: string;
  source: string;
  reason: string;
}

export interface PrincipalRevokeResponse {
  ok: boolean;
  tenantId: string;
  userId: string;
  revokedBefore: string;
  disconnectedSignals: number;
  closedProxies: number;
}

export interface AutoscaleSummary {
  slotsTotal?: number;
  slotsUsed?: number;
  slotsWarm?: number;
  desiredReplicas?: number;
  activeTurns?: number;
  value?: number;
}

export interface PresetDefinition {
  preset: string;
  role: string;
  capabilities: string[];
  allowTerminal: boolean;
  description: string;
}

export interface PairingStartResponse {
  code: string;
  expiresAt: string;
}

export class ControlAPI {
  constructor(private readonly getToken: () => string) {}

  private async request<T>(path: string, init?: { method?: string; body?: unknown }): Promise<T> {
    const headers: Record<string, string> = {};
    const tok = this.getToken().trim();
    if (tok) {
      headers['Authorization'] = `Bearer ${tok}`;
    }
    if (init?.body !== undefined) {
      headers['Content-Type'] = 'application/json';
    }
    const resp = await fetch(path, {
      method: init?.method ?? 'GET',
      headers,
      body: init?.body !== undefined ? JSON.stringify(init.body) : undefined,
    });
    const text = await resp.text();
    let parsed: unknown = null;
    try {
      parsed = text ? JSON.parse(text) : null;
    } catch {
      parsed = text;
    }
    if (!resp.ok) {
      const errObj = parsed as { code?: string; message?: string } | null;
      const msg = errObj?.message
        ? `${errObj.code ?? resp.status}: ${errObj.message}`
        : `HTTP ${resp.status}`;
      throw new Error(msg);
    }
    return parsed as T;
  }

  async healthz(): Promise<boolean> {
    try {
      const r = await fetch('/healthz');
      return r.ok;
    } catch {
      return false;
    }
  }

  listNodes(allUsers: boolean): Promise<{ nodes: NodeView[] }> {
    return this.request(`/v1/nodes${allUsers ? '?all=true' : ''}`);
  }

  batchNodeStatus(req: { nodeIds?: string[]; externalIds?: string[] }): Promise<BatchNodeStatusResponse> {
    return this.request('/v1/nodes/batch-status', { method: 'POST', body: req });
  }

  banNode(nodeId: string, ownerUserId?: string): Promise<NodeView> {
    const qs = ownerUserId ? `?ownerUserId=${encodeURIComponent(ownerUserId)}` : '';
    return this.request(`/v1/nodes/${encodeURIComponent(nodeId)}/ban${qs}`, { method: 'POST' });
  }

  unbanNode(nodeId: string, ownerUserId?: string): Promise<NodeView> {
    const qs = ownerUserId ? `?ownerUserId=${encodeURIComponent(ownerUserId)}` : '';
    return this.request(`/v1/nodes/${encodeURIComponent(nodeId)}/unban${qs}`, { method: 'POST' });
  }

  deleteNode(nodeId: string, ownerUserId?: string): Promise<{ ok: boolean }> {
    const qs = ownerUserId ? `?ownerUserId=${encodeURIComponent(ownerUserId)}` : '';
    return this.request(`/v1/nodes/${encodeURIComponent(nodeId)}${qs}`, { method: 'DELETE' });
  }

  listSandboxes(): Promise<{ sandboxes: SandboxView[] }> {
    return this.request('/v1/sandboxes');
  }

  sandboxAction(sandboxId: string, action: 'ensure' | 'suspend' | 'stop' | 'revoke'): Promise<unknown> {
    return this.request(`/v1/sandboxes/${encodeURIComponent(sandboxId)}/${action}`, { method: 'POST' });
  }

  topology(): Promise<TopologyResponse> {
    return this.request('/v1/topology');
  }

  listGrants(): Promise<{ grants: PolicyBinding[] }> {
    return this.request('/v1/grants');
  }

  createGrant(body: Record<string, unknown>): Promise<PolicyBinding> {
    return this.request('/v1/grants', { method: 'POST', body });
  }

  revokeGrant(id: string): Promise<{ ok: boolean }> {
    return this.request(`/v1/grants/${encodeURIComponent(id)}`, { method: 'DELETE' });
  }

  revokePrincipal(
    userId: string,
    body: { tenantId?: string; jti?: string; reason?: string },
  ): Promise<PrincipalRevokeResponse> {
    return this.request(`/v1/principals/${encodeURIComponent(userId)}/revoke`, {
      method: 'POST',
      body,
    });
  }

  simulatePolicy(body: Record<string, unknown>): Promise<PolicySimulateResponse> {
    return this.request('/v1/policy/simulate', { method: 'POST', body });
  }

  listPresets(): Promise<{ presets: PresetDefinition[]; capabilities: string[] }> {
    return this.request('/v1/policy/presets');
  }

  startPairing(ttlSeconds: number): Promise<PairingStartResponse> {
    return this.request('/v1/pair/start', { method: 'POST', body: { ttlSeconds } });
  }

  autoscaleSummary(): Promise<AutoscaleSummary> {
    return this.request('/v1/autoscale/metrics');
  }
}
