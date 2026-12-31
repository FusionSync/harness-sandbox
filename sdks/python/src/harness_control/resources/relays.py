"""Relays resource sub-client (/v1/relays/*)."""

from __future__ import annotations

from typing import Any

from harness_control.models import OkResponse, RelayAuthConfig, RelayEndpoint, RelayKind
from harness_control.resources._base import (
    AsyncResource,
    SyncResource,
    clean_params,
    quote_segment,
)


def _dump_auth_config(auth_config: RelayAuthConfig | dict[str, Any]) -> dict[str, Any]:
    if isinstance(auth_config, RelayAuthConfig):
        return auth_config.model_dump(by_alias=True, exclude_none=True)
    return dict(auth_config)


def _create_relay_payload(
    name: str,
    kind: RelayKind,
    endpoint: str,
    region: str | None,
    auth_config: RelayAuthConfig | dict[str, Any] | None,
    weight: int | None,
    enabled: bool | None,
    extra: dict[str, Any] | None,
) -> dict[str, Any]:
    payload: dict[str, Any] = {"name": name, "kind": kind, "endpoint": endpoint}
    if region is not None:
        payload["region"] = region
    if auth_config is not None:
        payload["authConfig"] = _dump_auth_config(auth_config)
    if weight is not None:
        payload["weight"] = weight
    if enabled is not None:
        payload["enabled"] = enabled
    if extra is not None:
        payload["extra"] = extra
    return payload


def _update_relay_payload(
    name: str | None,
    kind: RelayKind | None,
    endpoint: str | None,
    region: str | None,
    auth_config: RelayAuthConfig | dict[str, Any] | None,
    weight: int | None,
    enabled: bool | None,
    extra: dict[str, Any] | None,
) -> dict[str, Any]:
    payload: dict[str, Any] = {}
    if name is not None:
        payload["name"] = name
    if kind is not None:
        payload["kind"] = kind
    if endpoint is not None:
        payload["endpoint"] = endpoint
    if region is not None:
        payload["region"] = region
    if auth_config is not None:
        payload["authConfig"] = _dump_auth_config(auth_config)
    if weight is not None:
        payload["weight"] = weight
    if enabled is not None:
        payload["enabled"] = enabled
    if extra is not None:
        payload["extra"] = extra
    return payload


class RelaysResource(SyncResource):
    """Synchronous client for STUN/TURN/Circuit-Relay endpoints."""

    def list(
        self,
        *,
        kind: RelayKind | None = None,
        region: str | None = None,
        enabled: bool | None = None,
        accept_language: str | None = None,
    ) -> list[RelayEndpoint]:
        """GET /v1/relays — list configured relay endpoints."""
        data = self._client._request(
            "GET",
            "/v1/relays",
            params=clean_params({"kind": kind, "region": region, "enabled": enabled}),
            accept_language=accept_language,
        )
        return [RelayEndpoint.model_validate(item) for item in (data.get("relays") or [])]

    def create(
        self,
        name: str,
        kind: RelayKind,
        endpoint: str,
        *,
        region: str | None = None,
        auth_config: RelayAuthConfig | dict[str, Any] | None = None,
        weight: int | None = None,
        enabled: bool | None = None,
        extra: dict[str, Any] | None = None,
        accept_language: str | None = None,
    ) -> RelayEndpoint:
        """POST /v1/relays — create a relay endpoint (admin only)."""
        data = self._client._request(
            "POST",
            "/v1/relays",
            json=_create_relay_payload(
                name, kind, endpoint, region, auth_config, weight, enabled, extra
            ),
            accept_language=accept_language,
        )
        return RelayEndpoint.model_validate(data)

    def update(
        self,
        relay_id: str,
        *,
        name: str | None = None,
        kind: RelayKind | None = None,
        endpoint: str | None = None,
        region: str | None = None,
        auth_config: RelayAuthConfig | dict[str, Any] | None = None,
        weight: int | None = None,
        enabled: bool | None = None,
        extra: dict[str, Any] | None = None,
        accept_language: str | None = None,
    ) -> RelayEndpoint:
        """PATCH /v1/relays/{id} — update a relay endpoint (admin only)."""
        data = self._client._request(
            "PATCH",
            f"/v1/relays/{quote_segment(relay_id)}",
            json=_update_relay_payload(
                name, kind, endpoint, region, auth_config, weight, enabled, extra
            ),
            accept_language=accept_language,
        )
        return RelayEndpoint.model_validate(data)

    def delete(self, relay_id: str, *, accept_language: str | None = None) -> OkResponse:
        """DELETE /v1/relays/{id} — delete a relay endpoint (admin only)."""
        data = self._client._request(
            "DELETE",
            f"/v1/relays/{quote_segment(relay_id)}",
            accept_language=accept_language,
        )
        return OkResponse.model_validate(data)


class AsyncRelaysResource(AsyncResource):
    """Asynchronous client for STUN/TURN/Circuit-Relay endpoints."""

    async def list(
        self,
        *,
        kind: RelayKind | None = None,
        region: str | None = None,
        enabled: bool | None = None,
        accept_language: str | None = None,
    ) -> list[RelayEndpoint]:
        """GET /v1/relays — list configured relay endpoints."""
        data = await self._client._request(
            "GET",
            "/v1/relays",
            params=clean_params({"kind": kind, "region": region, "enabled": enabled}),
            accept_language=accept_language,
        )
        return [RelayEndpoint.model_validate(item) for item in (data.get("relays") or [])]

    async def create(
        self,
        name: str,
        kind: RelayKind,
        endpoint: str,
        *,
        region: str | None = None,
        auth_config: RelayAuthConfig | dict[str, Any] | None = None,
        weight: int | None = None,
        enabled: bool | None = None,
        extra: dict[str, Any] | None = None,
        accept_language: str | None = None,
    ) -> RelayEndpoint:
        """POST /v1/relays — create a relay endpoint (admin only)."""
        data = await self._client._request(
            "POST",
            "/v1/relays",
            json=_create_relay_payload(
                name, kind, endpoint, region, auth_config, weight, enabled, extra
            ),
            accept_language=accept_language,
        )
        return RelayEndpoint.model_validate(data)

    async def update(
        self,
        relay_id: str,
        *,
        name: str | None = None,
        kind: RelayKind | None = None,
        endpoint: str | None = None,
        region: str | None = None,
        auth_config: RelayAuthConfig | dict[str, Any] | None = None,
        weight: int | None = None,
        enabled: bool | None = None,
        extra: dict[str, Any] | None = None,
        accept_language: str | None = None,
    ) -> RelayEndpoint:
        """PATCH /v1/relays/{id} — update a relay endpoint (admin only)."""
        data = await self._client._request(
            "PATCH",
            f"/v1/relays/{quote_segment(relay_id)}",
            json=_update_relay_payload(
                name, kind, endpoint, region, auth_config, weight, enabled, extra
            ),
            accept_language=accept_language,
        )
        return RelayEndpoint.model_validate(data)

    async def delete(self, relay_id: str, *, accept_language: str | None = None) -> OkResponse:
        """DELETE /v1/relays/{id} — delete a relay endpoint (admin only)."""
        data = await self._client._request(
            "DELETE",
            f"/v1/relays/{quote_segment(relay_id)}",
            accept_language=accept_language,
        )
        return OkResponse.model_validate(data)
