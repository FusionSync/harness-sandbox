"""Policies, capabilities & signed tickets resource sub-client (/v1/policies/*, /v1/policy/*)."""

from __future__ import annotations

from collections.abc import Sequence
from datetime import datetime
from typing import Any

from harness_control.models import (
    DomainCapabilities,
    OkResponse,
    PolicyCapability,
    PolicyEffect,
    PolicyResourceType,
    PolicyRule,
    PolicySource,
    PolicySubjectType,
    PolicyTicket,
)
from harness_control.resources._base import (
    UNSET,
    AsyncResource,
    SyncResource,
    _UnsetType,
    clean_params,
    format_rfc3339,
    quote_segment,
)


def _create_policy_payload(
    domain: str,
    subject_type: PolicySubjectType,
    subject_id: str,
    resource_type: PolicyResourceType,
    resource_id: str,
    action: str,
    effect: PolicyEffect,
    source: PolicySource | None,
    conditions: dict[str, Any] | None,
    expires_at: datetime | str | None,
    extra: dict[str, Any] | None,
) -> dict[str, Any]:
    payload: dict[str, Any] = {
        "domain": domain,
        "subjectType": subject_type,
        "subjectId": subject_id,
        "resourceType": resource_type,
        "resourceId": resource_id,
        "action": action,
        "effect": effect,
    }
    if source is not None:
        payload["source"] = source
    if conditions is not None:
        payload["conditions"] = conditions
    if expires_at is not None:
        payload["expiresAt"] = format_rfc3339(expires_at)
    if extra is not None:
        payload["extra"] = extra
    return payload


def _update_policy_payload(
    source: PolicySource | None,
    domain: str | None,
    subject_type: PolicySubjectType | None,
    subject_id: str | None,
    resource_type: PolicyResourceType | None,
    resource_id: str | None,
    action: str | None,
    effect: PolicyEffect | None,
    conditions: dict[str, Any] | None | _UnsetType,
    expires_at: datetime | str | None | _UnsetType,
    extra: dict[str, Any] | None | _UnsetType,
) -> dict[str, Any]:
    payload: dict[str, Any] = {}
    if source is not None:
        payload["source"] = source
    if domain is not None:
        payload["domain"] = domain
    if subject_type is not None:
        payload["subjectType"] = subject_type
    if subject_id is not None:
        payload["subjectId"] = subject_id
    if resource_type is not None:
        payload["resourceType"] = resource_type
    if resource_id is not None:
        payload["resourceId"] = resource_id
    if action is not None:
        payload["action"] = action
    if effect is not None:
        payload["effect"] = effect
    if not isinstance(conditions, _UnsetType):
        payload["conditions"] = conditions
    if not isinstance(expires_at, _UnsetType):
        payload["expiresAt"] = None if expires_at is None else format_rfc3339(expires_at)
    if not isinstance(extra, _UnsetType):
        payload["extra"] = extra
    return payload


def _register_capability_payload(
    domain: str,
    capabilities: Sequence[PolicyCapability | dict[str, Any]],
    description: str | None,
) -> dict[str, Any]:
    caps: list[dict[str, Any]] = []
    for item in capabilities:
        if isinstance(item, PolicyCapability):
            caps.append(item.model_dump(by_alias=True, exclude_none=True))
        else:
            caps.append(dict(item))
    payload: dict[str, Any] = {"domain": domain, "capabilities": caps}
    if description is not None:
        payload["description"] = description
    return payload


def _issue_ticket_payload(
    node_id: str,
    domain: str | None,
    session_id: str | None,
    ttl_seconds: int | None,
) -> dict[str, Any]:
    payload: dict[str, Any] = {"nodeId": node_id}
    if domain is not None:
        payload["domain"] = domain
    if session_id is not None:
        payload["sessionId"] = session_id
    if ttl_seconds is not None:
        payload["ttlSeconds"] = ttl_seconds
    return payload


class PoliciesResource(SyncResource):
    """Synchronous client for source-prioritized ACL policies, capabilities, and tickets."""

    def list(
        self,
        *,
        domain: str | None = None,
        source: PolicySource | None = None,
        subject_id: str | None = None,
        resource_type: PolicyResourceType | None = None,
        resource_id: str | None = None,
        accept_language: str | None = None,
    ) -> list[PolicyRule]:
        """GET /v1/policies — list ACL policy rules matching optional filters."""
        data = self._client._request(
            "GET",
            "/v1/policies",
            params=clean_params(
                {
                    "domain": domain,
                    "source": source,
                    "subject_id": subject_id,
                    "resource_type": resource_type,
                    "resource_id": resource_id,
                }
            ),
            accept_language=accept_language,
        )
        return [PolicyRule.model_validate(item) for item in (data.get("policies") or [])]

    def create(
        self,
        *,
        domain: str,
        subject_type: PolicySubjectType,
        subject_id: str,
        resource_type: PolicyResourceType,
        resource_id: str,
        action: str,
        effect: PolicyEffect,
        source: PolicySource | None = None,
        conditions: dict[str, Any] | None = None,
        expires_at: datetime | str | None = None,
        extra: dict[str, Any] | None = None,
        accept_language: str | None = None,
    ) -> PolicyRule:
        """POST /v1/policies — idempotently create or upsert a policy rule by 7-column key."""
        data = self._client._request(
            "POST",
            "/v1/policies",
            json=_create_policy_payload(
                domain,
                subject_type,
                subject_id,
                resource_type,
                resource_id,
                action,
                effect,
                source,
                conditions,
                expires_at,
                extra,
            ),
            accept_language=accept_language,
        )
        return PolicyRule.model_validate(data)

    def update(
        self,
        policy_id: str,
        *,
        source: PolicySource | None = None,
        domain: str | None = None,
        subject_type: PolicySubjectType | None = None,
        subject_id: str | None = None,
        resource_type: PolicyResourceType | None = None,
        resource_id: str | None = None,
        action: str | None = None,
        effect: PolicyEffect | None = None,
        conditions: dict[str, Any] | None | _UnsetType = UNSET,
        expires_at: datetime | str | None | _UnsetType = UNSET,
        extra: dict[str, Any] | None | _UnsetType = UNSET,
        accept_language: str | None = None,
    ) -> PolicyRule:
        """PATCH /v1/policies/{id} — update a policy rule by UUID.

        Pass ``None`` explicitly for ``conditions``, ``expires_at``, or ``extra`` to clear
        the corresponding field on the server; omit them (default ``UNSET``) to preserve
        existing values.
        """
        data = self._client._request(
            "PATCH",
            f"/v1/policies/{quote_segment(policy_id)}",
            json=_update_policy_payload(
                source,
                domain,
                subject_type,
                subject_id,
                resource_type,
                resource_id,
                action,
                effect,
                conditions,
                expires_at,
                extra,
            ),
            accept_language=accept_language,
        )
        return PolicyRule.model_validate(data)

    def delete(self, policy_id: str, *, accept_language: str | None = None) -> OkResponse:
        """DELETE /v1/policies/{id} — delete a policy rule (enforces source priority)."""
        data = self._client._request(
            "DELETE",
            f"/v1/policies/{quote_segment(policy_id)}",
            accept_language=accept_language,
        )
        return OkResponse.model_validate(data)

    def list_capabilities(
        self, *, accept_language: str | None = None
    ) -> list[DomainCapabilities]:
        """GET /v1/policy/capabilities — list registered permission domains and actions."""
        data = self._client._request(
            "GET",
            "/v1/policy/capabilities",
            accept_language=accept_language,
        )
        return [DomainCapabilities.model_validate(item) for item in (data.get("domains") or [])]

    def register_capability(
        self,
        domain: str,
        capabilities: Sequence[PolicyCapability | dict[str, Any]],
        *,
        description: str | None = None,
        accept_language: str | None = None,
    ) -> DomainCapabilities:
        """POST /v1/policy/capabilities — register or extend a domain capability dictionary (admin only)."""
        data = self._client._request(
            "POST",
            "/v1/policy/capabilities",
            json=_register_capability_payload(domain, capabilities, description),
            accept_language=accept_language,
        )
        return DomainCapabilities.model_validate(data)

    def issue_ticket(
        self,
        node_id: str,
        *,
        domain: str | None = None,
        session_id: str | None = None,
        ttl_seconds: int | None = None,
        accept_language: str | None = None,
    ) -> PolicyTicket:
        """POST /v1/policy/ticket — issue a short-lived Ed25519 signed policy ticket."""
        data = self._client._request(
            "POST",
            "/v1/policy/ticket",
            json=_issue_ticket_payload(node_id, domain, session_id, ttl_seconds),
            accept_language=accept_language,
        )
        return PolicyTicket.model_validate(data)


class AsyncPoliciesResource(AsyncResource):
    """Asynchronous client for source-prioritized ACL policies, capabilities, and tickets."""

    async def list(
        self,
        *,
        domain: str | None = None,
        source: PolicySource | None = None,
        subject_id: str | None = None,
        resource_type: PolicyResourceType | None = None,
        resource_id: str | None = None,
        accept_language: str | None = None,
    ) -> list[PolicyRule]:
        """GET /v1/policies — list ACL policy rules matching optional filters."""
        data = await self._client._request(
            "GET",
            "/v1/policies",
            params=clean_params(
                {
                    "domain": domain,
                    "source": source,
                    "subject_id": subject_id,
                    "resource_type": resource_type,
                    "resource_id": resource_id,
                }
            ),
            accept_language=accept_language,
        )
        return [PolicyRule.model_validate(item) for item in (data.get("policies") or [])]

    async def create(
        self,
        *,
        domain: str,
        subject_type: PolicySubjectType,
        subject_id: str,
        resource_type: PolicyResourceType,
        resource_id: str,
        action: str,
        effect: PolicyEffect,
        source: PolicySource | None = None,
        conditions: dict[str, Any] | None = None,
        expires_at: datetime | str | None = None,
        extra: dict[str, Any] | None = None,
        accept_language: str | None = None,
    ) -> PolicyRule:
        """POST /v1/policies — idempotently create or upsert a policy rule by 7-column key."""
        data = await self._client._request(
            "POST",
            "/v1/policies",
            json=_create_policy_payload(
                domain,
                subject_type,
                subject_id,
                resource_type,
                resource_id,
                action,
                effect,
                source,
                conditions,
                expires_at,
                extra,
            ),
            accept_language=accept_language,
        )
        return PolicyRule.model_validate(data)

    async def update(
        self,
        policy_id: str,
        *,
        source: PolicySource | None = None,
        domain: str | None = None,
        subject_type: PolicySubjectType | None = None,
        subject_id: str | None = None,
        resource_type: PolicyResourceType | None = None,
        resource_id: str | None = None,
        action: str | None = None,
        effect: PolicyEffect | None = None,
        conditions: dict[str, Any] | None | _UnsetType = UNSET,
        expires_at: datetime | str | None | _UnsetType = UNSET,
        extra: dict[str, Any] | None | _UnsetType = UNSET,
        accept_language: str | None = None,
    ) -> PolicyRule:
        """PATCH /v1/policies/{id} — update a policy rule by UUID."""
        data = await self._client._request(
            "PATCH",
            f"/v1/policies/{quote_segment(policy_id)}",
            json=_update_policy_payload(
                source,
                domain,
                subject_type,
                subject_id,
                resource_type,
                resource_id,
                action,
                effect,
                conditions,
                expires_at,
                extra,
            ),
            accept_language=accept_language,
        )
        return PolicyRule.model_validate(data)

    async def delete(self, policy_id: str, *, accept_language: str | None = None) -> OkResponse:
        """DELETE /v1/policies/{id} — delete a policy rule (enforces source priority)."""
        data = await self._client._request(
            "DELETE",
            f"/v1/policies/{quote_segment(policy_id)}",
            accept_language=accept_language,
        )
        return OkResponse.model_validate(data)

    async def list_capabilities(
        self, *, accept_language: str | None = None
    ) -> list[DomainCapabilities]:
        """GET /v1/policy/capabilities — list registered permission domains and actions."""
        data = await self._client._request(
            "GET",
            "/v1/policy/capabilities",
            accept_language=accept_language,
        )
        return [DomainCapabilities.model_validate(item) for item in (data.get("domains") or [])]

    async def register_capability(
        self,
        domain: str,
        capabilities: Sequence[PolicyCapability | dict[str, Any]],
        *,
        description: str | None = None,
        accept_language: str | None = None,
    ) -> DomainCapabilities:
        """POST /v1/policy/capabilities — register or extend a domain capability dictionary (admin only)."""
        data = await self._client._request(
            "POST",
            "/v1/policy/capabilities",
            json=_register_capability_payload(domain, capabilities, description),
            accept_language=accept_language,
        )
        return DomainCapabilities.model_validate(data)

    async def issue_ticket(
        self,
        node_id: str,
        *,
        domain: str | None = None,
        session_id: str | None = None,
        ttl_seconds: int | None = None,
        accept_language: str | None = None,
    ) -> PolicyTicket:
        """POST /v1/policy/ticket — issue a short-lived Ed25519 signed policy ticket."""
        data = await self._client._request(
            "POST",
            "/v1/policy/ticket",
            json=_issue_ticket_payload(node_id, domain, session_id, ttl_seconds),
            accept_language=accept_language,
        )
        return PolicyTicket.model_validate(data)
