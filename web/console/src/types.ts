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

export interface ApiErrorBody {
  code?: string;
  message?: string;
}

export interface SetupStatusResponse {
  initialized: boolean;
}

export interface UserView {
  id: string;
  authProvider: string;
  authSubject: string;
  username?: string;
  platformRole: PlatformRole;
  displayName: string;
  status: UserStatus;
  extra?: Record<string, unknown>;
  createdAt: string;
  updatedAt: string;
}

export interface AuthTokenResponse {
  token: string;
  expiresAt: string;
  user: UserView;
}

export interface PairingCodeResponse {
  code: string;
  expiresAt: string;
}

export interface NodeView {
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

export interface RelayAuthConfig {
  sharedSecret?: string;
  username?: string;
  credential?: string;
}

export interface RelayView {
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

export interface ConnectionRecordView {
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
  limits: InstanceLimits;
  mounts: InstanceMount[];
  idle_suspend_seconds: number;
}

export interface InstanceView {
  id: string;
  ownerId: string;
  nodeId?: string;
  provider: InstanceProvider;
  providerRef: string;
  desiredState: InstanceDesiredState;
  phase: InstancePhase;
  leaseEpoch: number;
  spec: InstanceSpec;
  tunnelBase: string;
  extra?: Record<string, unknown>;
  createdAt: string;
  updatedAt: string;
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

export interface HostView {
  hostId: string;
  baseUrl: string;
  provider: string;
  draining: boolean;
  capacity: HostCapacity;
  memoryUsedMib?: number;
  memoryCapMib?: number;
  lastHeartbeat: string;
}

export interface PolicyRuleView {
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

export interface CapabilityDefinition {
  action: string;
  label?: string;
  description?: string;
  conditions?: string[];
}

export interface DomainCapabilities {
  domain: string;
  description?: string;
  capabilities: CapabilityDefinition[];
}
