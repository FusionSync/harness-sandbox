// ---------------------------------------------------------------------------
// Shared scalar & union types
// ---------------------------------------------------------------------------

export type PlatformRole = 'admin' | 'member';
export type UserStatus = 'active' | 'disabled';
export type NodeStatus = 'active' | 'archived';
export type RelayKind = 'stun' | 'turn' | 'relay';
export type PathKind = 'p2p' | 'turn' | 'relay';
export type ConnectionStatus = 'active' | 'closed' | 'rejected';
export type InstanceProvider = 'sandbox_slot' | 'k8s_container' | 'cloud_vm';
export type InstanceDesiredState = 'running' | 'stopped';
export type InstancePhase = 'pending' | 'running' | 'suspended' | 'stopped' | 'error';
export type PolicySource = 'admin' | 'external' | 'owner';
export type PolicySubjectType = 'user' | 'any';
export type PolicyResourceType = 'node' | 'instance' | '*';
export type PolicyEffect = 'allow' | 'deny';

export type FetchLike = (input: string | URL | Request, init?: RequestInit) => Promise<Response>;

export type TokenProvider = () => string | null | undefined | Promise<string | null | undefined>;

export interface HarnessControlClientOptions {
  baseUrl: string;
  token?: string;
  getToken?: TokenProvider;
  acceptLanguage?: string;
  timeoutMs?: number;
  fetch?: FetchLike;
  headers?: Record<string, string>;
}

export interface RequestOptions {
  acceptLanguage?: string;
  timeoutMs?: number;
  signal?: AbortSignal;
  headers?: Record<string, string>;
}

export interface HealthStatus {
  status: string;
}

export interface OkResponse {
  ok: boolean;
}

// ---------------------------------------------------------------------------
// 1. Auth
// ---------------------------------------------------------------------------

export interface SetupStatus {
  initialized: boolean;
}

export interface SetupRequest {
  username: string;
  password: string;
  displayName?: string;
}

export interface LoginRequest {
  username: string;
  password: string;
}

export interface ChangePasswordRequest {
  oldPassword: string;
  newPassword: string;
}

export interface User {
  id: string;
  authProvider: string;
  authSubject: string;
  username?: string;
  platformRole: PlatformRole;
  displayName: string;
  status: UserStatus;
  extra?: Record<string, unknown>;
  createdBy?: string;
  updatedBy?: string;
  createdAt: string;
  updatedAt: string;
}

export interface AuthTokenResponse {
  token: string;
  expiresAt: string;
  user: User;
}

// ---------------------------------------------------------------------------
// 2. Users
// ---------------------------------------------------------------------------

export interface ListUsersFilter {
  status?: UserStatus;
  authProvider?: string;
  q?: string;
}

export interface CreateUserRequest {
  username: string;
  password: string;
  displayName?: string;
  platformRole?: PlatformRole;
  extra?: Record<string, unknown>;
}

export interface UpdateUserRequest {
  displayName?: string;
  platformRole?: PlatformRole;
  status?: UserStatus;
  extra?: Record<string, unknown>;
}

export interface ResetPasswordRequest {
  newPassword: string;
}

export interface UpsertExternalUserRequest {
  authProvider: string;
  authSubject: string;
  username?: string;
  displayName?: string;
  platformRole?: PlatformRole;
  status?: UserStatus;
  extra?: Record<string, unknown>;
}

// ---------------------------------------------------------------------------
// 3. Nodes & Pairing
// ---------------------------------------------------------------------------

export interface Node {
  id: string;
  deviceNetId: string;
  publicKey: string;
  ownerId: string;
  displayName: string;
  capabilities: string[];
  status: NodeStatus;
  presence: string;
  bootId?: string;
  endpoints?: string[];
  lastSeenAt?: string;
  extra?: Record<string, unknown>;
  createdAt: string;
  updatedAt: string;
}

export interface ListNodesFilter {
  status?: NodeStatus;
  ids?: string[] | string;
  ownerId?: string;
}

export interface UpdateNodeRequest {
  displayName?: string;
  capabilities?: string[];
  extra?: Record<string, unknown>;
}

export interface StartPairingRequest {
  ttlSeconds?: number;
}

export interface PairingCode {
  code: string;
  expiresAt: string;
}

export interface ExchangePairingRequest {
  code: string;
  nodeId?: string;
  ttlSeconds?: number;
}

export interface PairExchangeResponse {
  token: string;
  tenantId: string;
  userId: string;
  subject: string;
  expiresAt: string;
}

// ---------------------------------------------------------------------------
// 4. Relays
// ---------------------------------------------------------------------------

export interface RelayAuthConfig {
  sharedSecret?: string;
  username?: string;
  credential?: string;
}

export interface RelayEndpoint {
  id: string;
  name: string;
  kind: RelayKind;
  endpoint: string;
  region: string;
  hasAuthConfig: boolean;
  weight: number;
  enabled: boolean;
  extra?: Record<string, unknown>;
  createdAt: string;
  updatedAt: string;
}

export interface ListRelaysFilter {
  kind?: RelayKind;
  region?: string;
  enabled?: boolean;
}

export interface CreateRelayRequest {
  name: string;
  kind: RelayKind;
  endpoint: string;
  region?: string;
  authConfig?: RelayAuthConfig;
  weight?: number;
  enabled?: boolean;
  extra?: Record<string, unknown>;
}

export interface UpdateRelayRequest {
  name?: string;
  kind?: RelayKind;
  endpoint?: string;
  region?: string;
  authConfig?: RelayAuthConfig;
  weight?: number;
  enabled?: boolean;
  extra?: Record<string, unknown>;
}

// ---------------------------------------------------------------------------
// 5. Connections
// ---------------------------------------------------------------------------

export interface ConnectionRecord {
  id: string;
  startedAt: string;
  connectionId: string;
  srcNodeId: string;
  srcOwnerId: string;
  dstNodeId: string;
  dstOwnerId: string;
  capability: string;
  pathKind: PathKind;
  relayEndpoint: string;
  rttMs?: number;
  status: ConnectionStatus;
  closeReason: string;
  endedAt?: string;
}

export interface ConnectionListResponse {
  connections: ConnectionRecord[];
  total: number;
}

export interface ListConnectionsFilter {
  status?: ConnectionStatus;
  pathKind?: PathKind;
  nodeId?: string;
  from?: string | Date;
  to?: string | Date;
  limit?: number;
  offset?: number;
}

export interface ReportConnectionRequest {
  connectionId?: string;
  srcNodeId: string;
  srcOwnerId?: string;
  dstNodeId: string;
  dstOwnerId?: string;
  capability?: string;
  pathKind: PathKind;
  relayEndpoint?: string;
  rttMs?: number;
  status: ConnectionStatus;
  closeReason?: string;
  startedAt?: string | Date;
  endedAt?: string | Date;
}

// ---------------------------------------------------------------------------
// 6. Instances & Hosts
// ---------------------------------------------------------------------------

export interface InstanceLimits {
  cpu_milli: number;
  memory_mib: number;
  pids: number;
}

export interface InstanceMount {
  name: string;
  source: string;
  target: string;
  read_only: boolean;
}

export interface InstanceSpec {
  limits?: Partial<InstanceLimits>;
  mounts?: InstanceMount[];
  idle_suspend_seconds?: number;
}

export interface Instance {
  id: string;
  ownerId: string;
  nodeId?: string;
  provider: InstanceProvider;
  providerRef: string;
  desiredState: InstanceDesiredState;
  phase: InstancePhase;
  leaseEpoch: number;
  spec: {
    limits: InstanceLimits;
    mounts: InstanceMount[];
    idle_suspend_seconds: number;
  };
  tunnelBase: string;
  extra?: Record<string, unknown>;
  createdAt: string;
  updatedAt: string;
}

export interface ListInstancesFilter {
  phase?: InstancePhase;
  provider?: InstanceProvider;
  ownerId?: string;
}

export interface CreateInstanceRequest {
  ownerId?: string;
  nodeId?: string;
  provider?: InstanceProvider;
  desiredState?: InstanceDesiredState;
  spec?: InstanceSpec;
  extra?: Record<string, unknown>;
  startNow?: boolean;
}

export interface HostCapacity {
  slotsTotal: number;
  slotsUsed: number;
  slotsWarm: number;
  activeTurns: number;
  draining: boolean;
  isolationLevel?: string;
  memoryAvailableBytes?: number;
}

export interface HostInfo {
  hostId: string;
  baseUrl: string;
  provider: string;
  draining: boolean;
  capacity: HostCapacity;
  memoryUsedMib?: number;
  memoryCapMib?: number;
  lastHeartbeat: string;
}

export interface RegisterHostRequest {
  hostId: string;
  baseUrl: string;
  provider?: string;
  capacity?: Partial<HostCapacity>;
}

export interface HeartbeatHostRequest {
  hostId: string;
  baseUrl?: string;
  capacity?: Partial<HostCapacity>;
  memoryUsedMib?: number;
  memoryCapMib?: number;
}

// ---------------------------------------------------------------------------
// 7. Policies, Capabilities & Tickets
// ---------------------------------------------------------------------------

export interface PolicyRule {
  id: string;
  source: PolicySource;
  domain: string;
  subjectType: PolicySubjectType;
  subjectId: string;
  resourceType: PolicyResourceType;
  resourceId: string;
  action: string;
  effect: PolicyEffect;
  conditions?: Record<string, unknown>;
  expiresAt?: string;
  extra?: Record<string, unknown>;
  createdBy?: string;
  updatedBy?: string;
  createdAt: string;
  updatedAt: string;
}

export interface ListPoliciesFilter {
  domain?: string;
  source?: PolicySource;
  subjectId?: string;
  resourceType?: PolicyResourceType;
  resourceId?: string;
}

export interface CreatePolicyRequest {
  source?: PolicySource;
  domain: string;
  subjectType: PolicySubjectType;
  subjectId: string;
  resourceType: PolicyResourceType;
  resourceId: string;
  action: string;
  effect: PolicyEffect;
  conditions?: Record<string, unknown>;
  expiresAt?: string | Date | null;
  extra?: Record<string, unknown>;
}

export interface UpdatePolicyRequest {
  source?: PolicySource;
  domain?: string;
  subjectType?: PolicySubjectType;
  subjectId?: string;
  resourceType?: PolicyResourceType;
  resourceId?: string;
  action?: string;
  effect?: PolicyEffect;
  /** Pass null to explicitly clear conditions; omit (undefined) to keep existing value. */
  conditions?: Record<string, unknown> | null;
  /** Pass null to explicitly clear expiresAt; omit (undefined) to keep existing value. */
  expiresAt?: string | Date | null;
  /** Pass null to explicitly clear extra; omit (undefined) to keep existing value. */
  extra?: Record<string, unknown> | null;
}

export interface PolicyCapability {
  action: string;
  label?: string;
  description?: string;
  conditions?: string[];
}

export interface PolicyDomainCapabilities {
  domain: string;
  description?: string;
  capabilities: PolicyCapability[];
}

export interface RegisterCapabilityRequest {
  domain: string;
  description?: string;
  capabilities: PolicyCapability[];
}

export interface PolicyConditions {
  paths?: string[];
  readonly?: boolean;
  session_id?: string;
  session_ids?: string[];
}

export interface PolicyTicketActionRule {
  action: string;
  effect: PolicyEffect;
  reason?: string;
  conditions?: PolicyConditions;
}

export interface PolicyTicketClaims {
  domain: string;
  node_id: string;
  owner_id: string;
  is_owner: boolean;
  session_id?: string;
  allow?: string[];
  deny?: string[];
  conditions?: PolicyConditions;
  rules?: PolicyTicketActionRule[];
  domain_claims?: Record<string, unknown>;
  sub?: string;
  jti?: string;
  iat?: number;
  exp?: number;
}

export interface IssuePolicyTicketRequest {
  nodeId: string;
  domain: string;
  sessionId?: string;
  ttlSeconds?: number;
}

export interface PolicyTicket {
  ticket: string;
  publicKey: string;
  claims: PolicyTicketClaims;
}
