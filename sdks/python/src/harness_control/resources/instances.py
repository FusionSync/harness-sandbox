"""Instances & fixed-container hosts resource sub-client (/v1/instances/*, /v1/hosts/*)."""

from __future__ import annotations

from typing import Any

from harness_control.models import (
    HostCapacity,
    HostInfo,
    Instance,
    InstanceDesiredState,
    InstancePhase,
    InstanceProvider,
    InstanceSpec,
    OkResponse,
)
from harness_control.resources._base import (
    AsyncResource,
    SyncResource,
    clean_params,
    quote_segment,
)


def _dump_spec(spec: InstanceSpec | dict[str, Any]) -> dict[str, Any]:
    if isinstance(spec, InstanceSpec):
        return spec.model_dump(by_alias=True)
    return dict(spec)


def _dump_capacity(capacity: HostCapacity | dict[str, Any]) -> dict[str, Any]:
    if isinstance(capacity, HostCapacity):
        return capacity.model_dump(by_alias=True, exclude_none=True)
    return dict(capacity)


def _create_instance_payload(
    owner_id: str | None,
    node_id: str | None,
    provider: InstanceProvider | None,
    desired_state: InstanceDesiredState | None,
    spec: InstanceSpec | dict[str, Any] | None,
    extra: dict[str, Any] | None,
    start_now: bool | None,
) -> dict[str, Any]:
    payload: dict[str, Any] = {}
    if owner_id is not None:
        payload["ownerId"] = owner_id
    if node_id is not None:
        payload["nodeId"] = node_id
    if provider is not None:
        payload["provider"] = provider
    if desired_state is not None:
        payload["desiredState"] = desired_state
    if spec is not None:
        payload["spec"] = _dump_spec(spec)
    if extra is not None:
        payload["extra"] = extra
    if start_now is not None:
        payload["startNow"] = start_now
    return payload


def _build_proxy_url(base_url: str, instance_id: str, path: str = "") -> str:
    root = base_url.rstrip("/")
    encoded_id = quote_segment(instance_id)
    cleaned = path.lstrip("/")
    if not cleaned:
        return f"{root}/v1/instances/{encoded_id}/proxy/"
    return f"{root}/v1/instances/{encoded_id}/proxy/{cleaned}"


class InstancesResource(SyncResource):
    """Synchronous client for compute instances and fixed-container supervisor hosts."""

    def list(
        self,
        *,
        phase: InstancePhase | None = None,
        provider: InstanceProvider | None = None,
        owner_id: str | None = None,
        accept_language: str | None = None,
    ) -> list[Instance]:
        """GET /v1/instances — list compute instances visible to the caller."""
        data = self._client._request(
            "GET",
            "/v1/instances",
            params=clean_params({"phase": phase, "provider": provider, "owner_id": owner_id}),
            accept_language=accept_language,
        )
        return [Instance.model_validate(item) for item in (data.get("instances") or [])]

    def create(
        self,
        *,
        owner_id: str | None = None,
        node_id: str | None = None,
        provider: InstanceProvider | None = None,
        desired_state: InstanceDesiredState | None = None,
        spec: InstanceSpec | dict[str, Any] | None = None,
        extra: dict[str, Any] | None = None,
        start_now: bool | None = None,
        accept_language: str | None = None,
    ) -> Instance:
        """POST /v1/instances — create a compute instance."""
        data = self._client._request(
            "POST",
            "/v1/instances",
            json=_create_instance_payload(
                owner_id, node_id, provider, desired_state, spec, extra, start_now
            ),
            accept_language=accept_language,
        )
        return Instance.model_validate(data)

    def get(self, instance_id: str, *, accept_language: str | None = None) -> Instance:
        """GET /v1/instances/{id} — fetch compute instance details."""
        data = self._client._request(
            "GET",
            f"/v1/instances/{quote_segment(instance_id)}",
            accept_language=accept_language,
        )
        return Instance.model_validate(data)

    def delete(self, instance_id: str, *, accept_language: str | None = None) -> OkResponse:
        """DELETE /v1/instances/{id} — destroy an instance and archive any linked node."""
        data = self._client._request(
            "DELETE",
            f"/v1/instances/{quote_segment(instance_id)}",
            accept_language=accept_language,
        )
        return OkResponse.model_validate(data)

    def start(self, instance_id: str, *, accept_language: str | None = None) -> Instance:
        """POST /v1/instances/{id}/start — start or wake an instance with lease epoch fencing."""
        data = self._client._request(
            "POST",
            f"/v1/instances/{quote_segment(instance_id)}/start",
            accept_language=accept_language,
        )
        return Instance.model_validate(data)

    def suspend(self, instance_id: str, *, accept_language: str | None = None) -> Instance:
        """POST /v1/instances/{id}/suspend — suspend a running instance (retains WakeHook)."""
        data = self._client._request(
            "POST",
            f"/v1/instances/{quote_segment(instance_id)}/suspend",
            accept_language=accept_language,
        )
        return Instance.model_validate(data)

    def stop(self, instance_id: str, *, accept_language: str | None = None) -> Instance:
        """POST /v1/instances/{id}/stop — stop an instance and set desiredState='stopped'."""
        data = self._client._request(
            "POST",
            f"/v1/instances/{quote_segment(instance_id)}/stop",
            accept_language=accept_language,
        )
        return Instance.model_validate(data)

    def proxy_url(self, instance_id: str, path: str = "") -> str:
        """Build the full data-plane proxy URL for an instance sub-path."""
        return _build_proxy_url(self._client.base_url, instance_id, path)

    def list_hosts(self, *, accept_language: str | None = None) -> list[HostInfo]:
        """GET /v1/hosts — list registered fixed-container supervisor hosts."""
        data = self._client._request(
            "GET",
            "/v1/hosts",
            accept_language=accept_language,
        )
        return [HostInfo.model_validate(item) for item in (data.get("hosts") or [])]

    def register_host(
        self,
        host_id: str,
        base_url: str,
        *,
        provider: str | None = None,
        capacity: HostCapacity | dict[str, Any] | None = None,
        accept_language: str | None = None,
    ) -> HostInfo:
        """POST /v1/hosts/register — register a supervisor host (admin only)."""
        payload: dict[str, Any] = {"hostId": host_id, "baseUrl": base_url}
        if provider is not None:
            payload["provider"] = provider
        if capacity is not None:
            payload["capacity"] = _dump_capacity(capacity)
        data = self._client._request(
            "POST",
            "/v1/hosts/register",
            json=payload,
            accept_language=accept_language,
        )
        return HostInfo.model_validate(data)

    def heartbeat_host(
        self,
        host_id: str,
        *,
        base_url: str | None = None,
        capacity: HostCapacity | dict[str, Any] | None = None,
        memory_used_mib: int | None = None,
        memory_cap_mib: int | None = None,
        accept_language: str | None = None,
    ) -> HostInfo:
        """POST /v1/hosts/heartbeat — report live slot capacity and memory headroom (admin only)."""
        payload: dict[str, Any] = {"hostId": host_id}
        if base_url is not None:
            payload["baseUrl"] = base_url
        if capacity is not None:
            payload["capacity"] = _dump_capacity(capacity)
        if memory_used_mib is not None:
            payload["memoryUsedMib"] = memory_used_mib
        if memory_cap_mib is not None:
            payload["memoryCapMib"] = memory_cap_mib
        data = self._client._request(
            "POST",
            "/v1/hosts/heartbeat",
            json=payload,
            accept_language=accept_language,
        )
        return HostInfo.model_validate(data)


class AsyncInstancesResource(AsyncResource):
    """Asynchronous client for compute instances and fixed-container supervisor hosts."""

    async def list(
        self,
        *,
        phase: InstancePhase | None = None,
        provider: InstanceProvider | None = None,
        owner_id: str | None = None,
        accept_language: str | None = None,
    ) -> list[Instance]:
        """GET /v1/instances — list compute instances visible to the caller."""
        data = await self._client._request(
            "GET",
            "/v1/instances",
            params=clean_params({"phase": phase, "provider": provider, "owner_id": owner_id}),
            accept_language=accept_language,
        )
        return [Instance.model_validate(item) for item in (data.get("instances") or [])]

    async def create(
        self,
        *,
        owner_id: str | None = None,
        node_id: str | None = None,
        provider: InstanceProvider | None = None,
        desired_state: InstanceDesiredState | None = None,
        spec: InstanceSpec | dict[str, Any] | None = None,
        extra: dict[str, Any] | None = None,
        start_now: bool | None = None,
        accept_language: str | None = None,
    ) -> Instance:
        """POST /v1/instances — create a compute instance."""
        data = await self._client._request(
            "POST",
            "/v1/instances",
            json=_create_instance_payload(
                owner_id, node_id, provider, desired_state, spec, extra, start_now
            ),
            accept_language=accept_language,
        )
        return Instance.model_validate(data)

    async def get(self, instance_id: str, *, accept_language: str | None = None) -> Instance:
        """GET /v1/instances/{id} — fetch compute instance details."""
        data = await self._client._request(
            "GET",
            f"/v1/instances/{quote_segment(instance_id)}",
            accept_language=accept_language,
        )
        return Instance.model_validate(data)

    async def delete(self, instance_id: str, *, accept_language: str | None = None) -> OkResponse:
        """DELETE /v1/instances/{id} — destroy an instance and archive any linked node."""
        data = await self._client._request(
            "DELETE",
            f"/v1/instances/{quote_segment(instance_id)}",
            accept_language=accept_language,
        )
        return OkResponse.model_validate(data)

    async def start(self, instance_id: str, *, accept_language: str | None = None) -> Instance:
        """POST /v1/instances/{id}/start — start or wake an instance with lease epoch fencing."""
        data = await self._client._request(
            "POST",
            f"/v1/instances/{quote_segment(instance_id)}/start",
            accept_language=accept_language,
        )
        return Instance.model_validate(data)

    async def suspend(self, instance_id: str, *, accept_language: str | None = None) -> Instance:
        """POST /v1/instances/{id}/suspend — suspend a running instance (retains WakeHook)."""
        data = await self._client._request(
            "POST",
            f"/v1/instances/{quote_segment(instance_id)}/suspend",
            accept_language=accept_language,
        )
        return Instance.model_validate(data)

    async def stop(self, instance_id: str, *, accept_language: str | None = None) -> Instance:
        """POST /v1/instances/{id}/stop — stop an instance and set desiredState='stopped'."""
        data = await self._client._request(
            "POST",
            f"/v1/instances/{quote_segment(instance_id)}/stop",
            accept_language=accept_language,
        )
        return Instance.model_validate(data)

    def proxy_url(self, instance_id: str, path: str = "") -> str:
        """Build the full data-plane proxy URL for an instance sub-path."""
        return _build_proxy_url(self._client.base_url, instance_id, path)

    async def list_hosts(self, *, accept_language: str | None = None) -> list[HostInfo]:
        """GET /v1/hosts — list registered fixed-container supervisor hosts."""
        data = await self._client._request(
            "GET",
            "/v1/hosts",
            accept_language=accept_language,
        )
        return [HostInfo.model_validate(item) for item in (data.get("hosts") or [])]

    async def register_host(
        self,
        host_id: str,
        base_url: str,
        *,
        provider: str | None = None,
        capacity: HostCapacity | dict[str, Any] | None = None,
        accept_language: str | None = None,
    ) -> HostInfo:
        """POST /v1/hosts/register — register a supervisor host (admin only)."""
        payload: dict[str, Any] = {"hostId": host_id, "baseUrl": base_url}
        if provider is not None:
            payload["provider"] = provider
        if capacity is not None:
            payload["capacity"] = _dump_capacity(capacity)
        data = await self._client._request(
            "POST",
            "/v1/hosts/register",
            json=payload,
            accept_language=accept_language,
        )
        return HostInfo.model_validate(data)

    async def heartbeat_host(
        self,
        host_id: str,
        *,
        base_url: str | None = None,
        capacity: HostCapacity | dict[str, Any] | None = None,
        memory_used_mib: int | None = None,
        memory_cap_mib: int | None = None,
        accept_language: str | None = None,
    ) -> HostInfo:
        """POST /v1/hosts/heartbeat — report live slot capacity and memory headroom (admin only)."""
        payload: dict[str, Any] = {"hostId": host_id}
        if base_url is not None:
            payload["baseUrl"] = base_url
        if capacity is not None:
            payload["capacity"] = _dump_capacity(capacity)
        if memory_used_mib is not None:
            payload["memoryUsedMib"] = memory_used_mib
        if memory_cap_mib is not None:
            payload["memoryCapMib"] = memory_cap_mib
        data = await self._client._request(
            "POST",
            "/v1/hosts/heartbeat",
            json=payload,
            accept_language=accept_language,
        )
        return HostInfo.model_validate(data)
