"""Nodes & pairing resource sub-client (/v1/nodes/*, /v1/pair/*)."""

from __future__ import annotations

from collections.abc import Iterable
from typing import Any

from harness_control.models import Node, NodeStatus, PairExchangeResponse, PairingCode
from harness_control.resources._base import (
    AsyncResource,
    SyncResource,
    clean_params,
    quote_segment,
)


def _list_nodes_params(
    status: NodeStatus | None,
    ids: Iterable[str] | str | None,
    owner_id: str | None,
) -> dict[str, str]:
    ids_param: str | None
    if ids is None:
        ids_param = None
    elif isinstance(ids, str):
        ids_param = ids
    else:
        ids_param = ",".join(str(item).strip() for item in ids if str(item).strip())
    return clean_params({"status": status, "ids": ids_param, "owner_id": owner_id})


def _update_node_payload(
    display_name: str | None,
    capabilities: list[str] | None,
    extra: dict[str, Any] | None,
) -> dict[str, Any]:
    payload: dict[str, Any] = {}
    if display_name is not None:
        payload["displayName"] = display_name
    if capabilities is not None:
        payload["capabilities"] = capabilities
    if extra is not None:
        payload["extra"] = extra
    return payload


def _exchange_pairing_payload(
    code: str,
    node_id: str | None,
    ttl_seconds: int | None,
) -> dict[str, Any]:
    payload: dict[str, Any] = {"code": code}
    if node_id is not None:
        payload["nodeId"] = node_id
    if ttl_seconds is not None:
        payload["ttlSeconds"] = ttl_seconds
    return payload


class NodesResource(SyncResource):
    """Synchronous client for DeviceNet nodes and one-time pairing endpoints."""

    def list(
        self,
        *,
        status: NodeStatus | None = None,
        ids: Iterable[str] | str | None = None,
        owner_id: str | None = None,
        accept_language: str | None = None,
    ) -> list[Node]:
        """GET /v1/nodes — list visible nodes filtered by status, IDs, or owner."""
        data = self._client._request(
            "GET",
            "/v1/nodes",
            params=_list_nodes_params(status, ids, owner_id),
            accept_language=accept_language,
        )
        return [Node.model_validate(item) for item in (data.get("nodes") or [])]

    def get(self, node_id: str, *, accept_language: str | None = None) -> Node:
        """GET /v1/nodes/{id} — fetch node detail by UUID."""
        data = self._client._request(
            "GET",
            f"/v1/nodes/{quote_segment(node_id)}",
            accept_language=accept_language,
        )
        return Node.model_validate(data)

    def update(
        self,
        node_id: str,
        *,
        display_name: str | None = None,
        capabilities: list[str] | None = None,
        extra: dict[str, Any] | None = None,
        accept_language: str | None = None,
    ) -> Node:
        """PATCH /v1/nodes/{id} — update node display name, capabilities, or metadata."""
        data = self._client._request(
            "PATCH",
            f"/v1/nodes/{quote_segment(node_id)}",
            json=_update_node_payload(display_name, capabilities, extra),
            accept_language=accept_language,
        )
        return Node.model_validate(data)

    def archive(self, node_id: str, *, accept_language: str | None = None) -> Node:
        """POST /v1/nodes/{id}/archive — archive a node (soft-retire; never hard-deleted)."""
        data = self._client._request(
            "POST",
            f"/v1/nodes/{quote_segment(node_id)}/archive",
            accept_language=accept_language,
        )
        return Node.model_validate(data)

    def start_pairing(
        self,
        *,
        ttl_seconds: int | None = None,
        accept_language: str | None = None,
    ) -> PairingCode:
        """POST /v1/pair/start — generate a short-lived one-time pairing code."""
        payload: dict[str, Any] = {}
        if ttl_seconds is not None:
            payload["ttlSeconds"] = ttl_seconds
        data = self._client._request(
            "POST",
            "/v1/pair/start",
            json=payload,
            accept_language=accept_language,
        )
        return PairingCode.model_validate(data)

    def exchange_pairing(
        self,
        code: str,
        *,
        node_id: str | None = None,
        ttl_seconds: int | None = None,
        accept_language: str | None = None,
    ) -> PairExchangeResponse:
        """POST /v1/pair/exchange — redeem a one-time pairing code for a signed node JWT."""
        data = self._client._request(
            "POST",
            "/v1/pair/exchange",
            json=_exchange_pairing_payload(code, node_id, ttl_seconds),
            auth=False,
            accept_language=accept_language,
        )
        return PairExchangeResponse.model_validate(data)


class AsyncNodesResource(AsyncResource):
    """Asynchronous client for DeviceNet nodes and one-time pairing endpoints."""

    async def list(
        self,
        *,
        status: NodeStatus | None = None,
        ids: Iterable[str] | str | None = None,
        owner_id: str | None = None,
        accept_language: str | None = None,
    ) -> list[Node]:
        """GET /v1/nodes — list visible nodes filtered by status, IDs, or owner."""
        data = await self._client._request(
            "GET",
            "/v1/nodes",
            params=_list_nodes_params(status, ids, owner_id),
            accept_language=accept_language,
        )
        return [Node.model_validate(item) for item in (data.get("nodes") or [])]

    async def get(self, node_id: str, *, accept_language: str | None = None) -> Node:
        """GET /v1/nodes/{id} — fetch node detail by UUID."""
        data = await self._client._request(
            "GET",
            f"/v1/nodes/{quote_segment(node_id)}",
            accept_language=accept_language,
        )
        return Node.model_validate(data)

    async def update(
        self,
        node_id: str,
        *,
        display_name: str | None = None,
        capabilities: list[str] | None = None,
        extra: dict[str, Any] | None = None,
        accept_language: str | None = None,
    ) -> Node:
        """PATCH /v1/nodes/{id} — update node display name, capabilities, or metadata."""
        data = await self._client._request(
            "PATCH",
            f"/v1/nodes/{quote_segment(node_id)}",
            json=_update_node_payload(display_name, capabilities, extra),
            accept_language=accept_language,
        )
        return Node.model_validate(data)

    async def archive(self, node_id: str, *, accept_language: str | None = None) -> Node:
        """POST /v1/nodes/{id}/archive — archive a node (soft-retire; never hard-deleted)."""
        data = await self._client._request(
            "POST",
            f"/v1/nodes/{quote_segment(node_id)}/archive",
            accept_language=accept_language,
        )
        return Node.model_validate(data)

    async def start_pairing(
        self,
        *,
        ttl_seconds: int | None = None,
        accept_language: str | None = None,
    ) -> PairingCode:
        """POST /v1/pair/start — generate a short-lived one-time pairing code."""
        payload: dict[str, Any] = {}
        if ttl_seconds is not None:
            payload["ttlSeconds"] = ttl_seconds
        data = await self._client._request(
            "POST",
            "/v1/pair/start",
            json=payload,
            accept_language=accept_language,
        )
        return PairingCode.model_validate(data)

    async def exchange_pairing(
        self,
        code: str,
        *,
        node_id: str | None = None,
        ttl_seconds: int | None = None,
        accept_language: str | None = None,
    ) -> PairExchangeResponse:
        """POST /v1/pair/exchange — redeem a one-time pairing code for a signed node JWT."""
        data = await self._client._request(
            "POST",
            "/v1/pair/exchange",
            json=_exchange_pairing_payload(code, node_id, ttl_seconds),
            auth=False,
            accept_language=accept_language,
        )
        return PairExchangeResponse.model_validate(data)
