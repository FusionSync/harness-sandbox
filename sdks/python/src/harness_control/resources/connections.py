"""Connections audit resource sub-client (/v1/connections/*)."""

from __future__ import annotations

from datetime import datetime
from typing import Any

from harness_control.models import (
    ConnectionList,
    ConnectionRecord,
    ConnectionStatus,
    PathKind,
)
from harness_control.resources._base import (
    AsyncResource,
    SyncResource,
    clean_params,
    format_rfc3339,
)


def _list_connections_params(
    status: ConnectionStatus | None,
    path_kind: PathKind | None,
    node_id: str | None,
    from_time: datetime | str | None,
    to_time: datetime | str | None,
    limit: int | None,
    offset: int | None,
) -> dict[str, str]:
    return clean_params(
        {
            "status": status,
            "path_kind": path_kind,
            "node_id": node_id,
            "from": from_time,
            "to": to_time,
            "limit": limit,
            "offset": offset,
        }
    )


def _report_connection_payload(
    src_node_id: str,
    dst_node_id: str,
    path_kind: PathKind,
    status: ConnectionStatus,
    connection_id: str | None,
    src_owner_id: str | None,
    dst_owner_id: str | None,
    capability: str | None,
    relay_endpoint: str | None,
    rtt_ms: int | None,
    close_reason: str | None,
    started_at: datetime | str | None,
    ended_at: datetime | str | None,
) -> dict[str, Any]:
    payload: dict[str, Any] = {
        "srcNodeId": src_node_id,
        "dstNodeId": dst_node_id,
        "pathKind": path_kind,
        "status": status,
    }
    if connection_id is not None:
        payload["connectionId"] = connection_id
    if src_owner_id is not None:
        payload["srcOwnerId"] = src_owner_id
    if dst_owner_id is not None:
        payload["dstOwnerId"] = dst_owner_id
    if capability is not None:
        payload["capability"] = capability
    if relay_endpoint is not None:
        payload["relayEndpoint"] = relay_endpoint
    if rtt_ms is not None:
        payload["rttMs"] = rtt_ms
    if close_reason is not None:
        payload["closeReason"] = close_reason
    if started_at is not None:
        payload["startedAt"] = format_rfc3339(started_at)
    if ended_at is not None:
        payload["endedAt"] = format_rfc3339(ended_at)
    return payload


class ConnectionsResource(SyncResource):
    """Synchronous client for partitioned connection audit records."""

    def list(
        self,
        *,
        status: ConnectionStatus | None = None,
        path_kind: PathKind | None = None,
        node_id: str | None = None,
        from_time: datetime | str | None = None,
        to_time: datetime | str | None = None,
        limit: int | None = None,
        offset: int | None = None,
        accept_language: str | None = None,
    ) -> ConnectionList:
        """GET /v1/connections — query partitioned connection audit records."""
        data = self._client._request(
            "GET",
            "/v1/connections",
            params=_list_connections_params(
                status, path_kind, node_id, from_time, to_time, limit, offset
            ),
            accept_language=accept_language,
        )
        return ConnectionList.model_validate(data)

    def report(
        self,
        *,
        src_node_id: str,
        dst_node_id: str,
        path_kind: PathKind,
        status: ConnectionStatus,
        connection_id: str | None = None,
        src_owner_id: str | None = None,
        dst_owner_id: str | None = None,
        capability: str | None = None,
        relay_endpoint: str | None = None,
        rtt_ms: int | None = None,
        close_reason: str | None = None,
        started_at: datetime | str | None = None,
        ended_at: datetime | str | None = None,
        accept_language: str | None = None,
    ) -> ConnectionRecord:
        """POST /v1/connections/report — insert or close a connection audit entry."""
        data = self._client._request(
            "POST",
            "/v1/connections/report",
            json=_report_connection_payload(
                src_node_id,
                dst_node_id,
                path_kind,
                status,
                connection_id,
                src_owner_id,
                dst_owner_id,
                capability,
                relay_endpoint,
                rtt_ms,
                close_reason,
                started_at,
                ended_at,
            ),
            accept_language=accept_language,
        )
        return ConnectionRecord.model_validate(data)


class AsyncConnectionsResource(AsyncResource):
    """Asynchronous client for partitioned connection audit records."""

    async def list(
        self,
        *,
        status: ConnectionStatus | None = None,
        path_kind: PathKind | None = None,
        node_id: str | None = None,
        from_time: datetime | str | None = None,
        to_time: datetime | str | None = None,
        limit: int | None = None,
        offset: int | None = None,
        accept_language: str | None = None,
    ) -> ConnectionList:
        """GET /v1/connections — query partitioned connection audit records."""
        data = await self._client._request(
            "GET",
            "/v1/connections",
            params=_list_connections_params(
                status, path_kind, node_id, from_time, to_time, limit, offset
            ),
            accept_language=accept_language,
        )
        return ConnectionList.model_validate(data)

    async def report(
        self,
        *,
        src_node_id: str,
        dst_node_id: str,
        path_kind: PathKind,
        status: ConnectionStatus,
        connection_id: str | None = None,
        src_owner_id: str | None = None,
        dst_owner_id: str | None = None,
        capability: str | None = None,
        relay_endpoint: str | None = None,
        rtt_ms: int | None = None,
        close_reason: str | None = None,
        started_at: datetime | str | None = None,
        ended_at: datetime | str | None = None,
        accept_language: str | None = None,
    ) -> ConnectionRecord:
        """POST /v1/connections/report — insert or close a connection audit entry."""
        data = await self._client._request(
            "POST",
            "/v1/connections/report",
            json=_report_connection_payload(
                src_node_id,
                dst_node_id,
                path_kind,
                status,
                connection_id,
                src_owner_id,
                dst_owner_id,
                capability,
                relay_endpoint,
                rtt_ms,
                close_reason,
                started_at,
                ended_at,
            ),
            accept_language=accept_language,
        )
        return ConnectionRecord.model_validate(data)
