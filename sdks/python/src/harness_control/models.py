"""Strongly typed Pydantic v2 models matching the harness-control v2 API contract."""

from __future__ import annotations

from datetime import datetime
from typing import Any, Literal

from pydantic import BaseModel, ConfigDict, Field, field_validator

PlatformRole = Literal["admin", "member"]
UserStatus = Literal["active", "disabled"]
NodeStatus = Literal["active", "archived"]
RelayKind = Literal["stun", "turn", "relay"]
PathKind = Literal["p2p", "turn", "relay"]
ConnectionStatus = Literal["active", "closed", "rejected"]
InstanceProvider = Literal["sandbox_slot", "k8s_container", "cloud_vm"]
InstanceDesiredState = Literal["running", "stopped"]
InstancePhase = Literal["pending", "running", "suspended", "stopped", "error"]
PolicySource = Literal["admin", "external", "owner"]
PolicySubjectType = Literal["user", "any"]
PolicyResourceType = Literal["node", "instance", "*"]
PolicyEffect = Literal["allow", "deny"]


class HarnessModel(BaseModel):
    """Base Pydantic model with camelCase alias support and forward-compatible extra fields."""

    model_config = ConfigDict(
        populate_by_name=True,
        extra="allow",
    )


class HealthStatus(HarnessModel):
    """Response from GET /healthz or GET /readyz."""

    status: str


class OkResponse(HarnessModel):
    """Generic acknowledgement response returned by mutating endpoints."""

    ok: bool


# ---------------------------------------------------------------------------
# 1. Auth & 2. Users
# ---------------------------------------------------------------------------


class SetupStatus(HarnessModel):
    """Response from GET /v1/auth/setup-status."""

    initialized: bool


class User(HarnessModel):
    """Platform identity returned by /v1/auth/* and /v1/users/*."""

    id: str
    auth_provider: str = Field(alias="authProvider")
    auth_subject: str = Field(alias="authSubject")
    username: str | None = None
    platform_role: PlatformRole = Field(alias="platformRole")
    display_name: str = Field(default="", alias="displayName")
    status: UserStatus
    extra: dict[str, Any] = Field(default_factory=dict)
    created_by: str | None = Field(default=None, alias="createdBy")
    updated_by: str | None = Field(default=None, alias="updatedBy")
    created_at: datetime = Field(alias="createdAt")
    updated_at: datetime = Field(alias="updatedAt")

    @field_validator("extra", mode="before")
    @classmethod
    def _coerce_extra(cls, value: Any) -> dict[str, Any]:
        return {} if value is None else value


class AuthTokenResponse(HarnessModel):
    """Response from POST /v1/auth/setup and POST /v1/auth/login."""

    token: str
    expires_at: datetime = Field(alias="expiresAt")
    user: User


# ---------------------------------------------------------------------------
# 3. Nodes & Pairing
# ---------------------------------------------------------------------------


class PairingCode(HarnessModel):
    """One-time pairing code returned by POST /v1/pair/start."""

    code: str
    expires_at: datetime = Field(alias="expiresAt")


class PairExchangeResponse(HarnessModel):
    """Signed node JWT bundle returned by POST /v1/pair/exchange."""

    token: str
    tenant_id: str = Field(alias="tenantId")
    user_id: str = Field(alias="userId")
    subject: str = ""
    expires_at: datetime = Field(alias="expiresAt")


class Node(HarnessModel):
    """Cryptographic DeviceNet node combined with live presence metadata."""

    id: str
    device_net_id: str = Field(alias="deviceNetId")
    public_key: str = Field(alias="publicKey")
    owner_id: str = Field(alias="ownerId")
    display_name: str = Field(default="", alias="displayName")
    capabilities: list[str] = Field(default_factory=list)
    status: NodeStatus
    presence: str = ""
    boot_id: str | None = Field(default=None, alias="bootId")
    endpoints: list[str] = Field(default_factory=list)
    last_seen_at: datetime | None = Field(default=None, alias="lastSeenAt")
    extra: dict[str, Any] = Field(default_factory=dict)
    created_at: datetime = Field(alias="createdAt")
    updated_at: datetime = Field(alias="updatedAt")

    @field_validator("capabilities", "endpoints", mode="before")
    @classmethod
    def _coerce_list(cls, value: Any) -> list[str]:
        return [] if value is None else value

    @field_validator("extra", mode="before")
    @classmethod
    def _coerce_extra(cls, value: Any) -> dict[str, Any]:
        return {} if value is None else value


# ---------------------------------------------------------------------------
# 4. Relays
# ---------------------------------------------------------------------------


class RelayAuthConfig(HarnessModel):
    """Secret credentials encrypted at rest into relay_endpoints.auth_config."""

    shared_secret: str | None = Field(default=None, alias="sharedSecret")
    username: str | None = None
    credential: str | None = None


class RelayEndpoint(HarnessModel):
    """STUN, TURN, or circuit-relay endpoint returned by /v1/relays."""

    id: str
    name: str
    kind: RelayKind
    endpoint: str
    region: str
    has_auth_config: bool = Field(alias="hasAuthConfig")
    weight: int
    enabled: bool
    extra: dict[str, Any] = Field(default_factory=dict)
    created_at: datetime = Field(alias="createdAt")
    updated_at: datetime = Field(alias="updatedAt")

    @field_validator("extra", mode="before")
    @classmethod
    def _coerce_extra(cls, value: Any) -> dict[str, Any]:
        return {} if value is None else value


# ---------------------------------------------------------------------------
# 5. Connections
# ---------------------------------------------------------------------------


class ConnectionRecord(HarnessModel):
    """Append-only connection audit fact row returned by /v1/connections."""

    id: str
    started_at: datetime = Field(alias="startedAt")
    connection_id: str = Field(alias="connectionId")
    src_node_id: str = Field(alias="srcNodeId")
    src_owner_id: str = Field(alias="srcOwnerId")
    dst_node_id: str = Field(alias="dstNodeId")
    dst_owner_id: str = Field(alias="dstOwnerId")
    capability: str = ""
    path_kind: PathKind = Field(alias="pathKind")
    relay_endpoint: str = Field(default="", alias="relayEndpoint")
    rtt_ms: int | None = Field(default=None, alias="rttMs")
    status: ConnectionStatus
    close_reason: str = Field(default="", alias="closeReason")
    ended_at: datetime | None = Field(default=None, alias="endedAt")


class ConnectionList(HarnessModel):
    """Paginated response from GET /v1/connections."""

    connections: list[ConnectionRecord] = Field(default_factory=list)
    total: int = 0

    @field_validator("connections", mode="before")
    @classmethod
    def _coerce_connections(cls, value: Any) -> list[Any]:
        return [] if value is None else value


# ---------------------------------------------------------------------------
# 6. Instances & Hosts
# ---------------------------------------------------------------------------


class InstanceLimits(HarnessModel):
    """Technical CPU, memory, and PID caps for an instance slot."""

    cpu_milli: int = 1000
    memory_mib: int = 1024
    pids: int = 256


class InstanceMount(HarnessModel):
    """Storage mount binding declared inside InstanceSpec."""

    name: str
    source: str
    target: str
    read_only: bool = False


class InstanceSpec(HarnessModel):
    """Pure technical specification persisted in instances.spec."""

    limits: InstanceLimits = Field(default_factory=InstanceLimits)
    mounts: list[InstanceMount] = Field(default_factory=list)
    idle_suspend_seconds: int = 1800

    @field_validator("mounts", mode="before")
    @classmethod
    def _coerce_mounts(cls, value: Any) -> list[Any]:
        return [] if value is None else value


class Instance(HarnessModel):
    """Compute instance returned by /v1/instances."""

    id: str
    owner_id: str = Field(alias="ownerId")
    node_id: str | None = Field(default=None, alias="nodeId")
    provider: InstanceProvider
    provider_ref: str = Field(default="", alias="providerRef")
    desired_state: InstanceDesiredState = Field(alias="desiredState")
    phase: InstancePhase
    lease_epoch: int = Field(alias="leaseEpoch")
    spec: InstanceSpec
    tunnel_base: str = Field(default="", alias="tunnelBase")
    extra: dict[str, Any] = Field(default_factory=dict)
    created_at: datetime = Field(alias="createdAt")
    updated_at: datetime = Field(alias="updatedAt")

    @field_validator("extra", mode="before")
    @classmethod
    def _coerce_extra(cls, value: Any) -> dict[str, Any]:
        return {} if value is None else value


class HostCapacity(HarnessModel):
    """Live supervisor slot capacity snapshot."""

    slots_total: int = Field(default=0, alias="slotsTotal")
    slots_used: int = Field(default=0, alias="slotsUsed")
    slots_warm: int = Field(default=0, alias="slotsWarm")
    active_turns: int = Field(default=0, alias="activeTurns")
    draining: bool = False
    isolation_level: str | None = Field(default=None, alias="isolationLevel")
    memory_available_bytes: int | None = Field(default=None, alias="memoryAvailableBytes")


class HostInfo(HarnessModel):
    """Fixed-container supervisor host returned by GET /v1/hosts."""

    host_id: str = Field(alias="hostId")
    base_url: str = Field(alias="baseUrl")
    provider: str = ""
    draining: bool = False
    capacity: HostCapacity = Field(default_factory=HostCapacity)
    memory_used_mib: int | None = Field(default=None, alias="memoryUsedMib")
    memory_cap_mib: int | None = Field(default=None, alias="memoryCapMib")
    last_heartbeat: datetime = Field(alias="lastHeartbeat")


# ---------------------------------------------------------------------------
# 7. Policies, Capabilities & Tickets
# ---------------------------------------------------------------------------


class PolicyRule(HarnessModel):
    """Source-prioritized ACL rule returned by /v1/policies."""

    id: str
    source: PolicySource
    domain: str
    subject_type: PolicySubjectType = Field(alias="subjectType")
    subject_id: str = Field(alias="subjectId")
    resource_type: PolicyResourceType = Field(alias="resourceType")
    resource_id: str = Field(alias="resourceId")
    action: str
    effect: PolicyEffect
    conditions: dict[str, Any] = Field(default_factory=dict)
    expires_at: datetime | None = Field(default=None, alias="expiresAt")
    extra: dict[str, Any] = Field(default_factory=dict)
    created_by: str | None = Field(default=None, alias="createdBy")
    updated_by: str | None = Field(default=None, alias="updatedBy")
    created_at: datetime = Field(alias="createdAt")
    updated_at: datetime = Field(alias="updatedAt")

    @field_validator("conditions", "extra", mode="before")
    @classmethod
    def _coerce_dict(cls, value: Any) -> dict[str, Any]:
        return {} if value is None else value


class PolicyCapability(HarnessModel):
    """Single action definition registered under a policy domain."""

    action: str
    label: str = ""
    description: str = ""
    conditions: list[str] = Field(default_factory=list)

    @field_validator("conditions", mode="before")
    @classmethod
    def _coerce_conditions(cls, value: Any) -> list[str]:
        return [] if value is None else value


class DomainCapabilities(HarnessModel):
    """Registered permission domain and its capability dictionary."""

    domain: str
    description: str = ""
    capabilities: list[PolicyCapability] = Field(default_factory=list)

    @field_validator("capabilities", mode="before")
    @classmethod
    def _coerce_capabilities(cls, value: Any) -> list[Any]:
        return [] if value is None else value


class PolicyConditions(HarnessModel):
    """Structured constraints resolved inside a signed policy ticket."""

    paths: list[str] = Field(default_factory=list)
    readonly: bool | None = None
    session_id: str | None = None
    session_ids: list[str] = Field(default_factory=list)

    @field_validator("paths", "session_ids", mode="before")
    @classmethod
    def _coerce_list(cls, value: Any) -> list[str]:
        return [] if value is None else value


class PolicyTicketActionRule(HarnessModel):
    """Resolved per-action authorization entry inside a signed policy ticket."""

    action: str
    effect: PolicyEffect
    reason: str = ""
    conditions: PolicyConditions = Field(default_factory=PolicyConditions)


class PolicyTicketClaims(HarnessModel):
    """Ed25519 JWT payload returned alongside a signed policy ticket."""

    domain: str
    node_id: str
    owner_id: str
    is_owner: bool
    session_id: str | None = None
    allow: list[str] = Field(default_factory=list)
    deny: list[str] = Field(default_factory=list)
    conditions: PolicyConditions = Field(default_factory=PolicyConditions)
    rules: list[PolicyTicketActionRule] = Field(default_factory=list)
    domain_claims: dict[str, Any] = Field(default_factory=dict)
    sub: str | None = None
    jti: str | None = None
    iat: int | None = None
    exp: int | None = None

    @field_validator("allow", "deny", "rules", mode="before")
    @classmethod
    def _coerce_list(cls, value: Any) -> list[Any]:
        return [] if value is None else value


class PolicyTicket(HarnessModel):
    """Response from POST /v1/policy/ticket."""

    ticket: str
    public_key: str = Field(alias="publicKey")
    claims: PolicyTicketClaims
