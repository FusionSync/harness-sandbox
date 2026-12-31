"""Shared request helpers and sentinel types for resource sub-clients."""

from __future__ import annotations

from datetime import datetime, timezone
from typing import TYPE_CHECKING, Any, Final
from urllib.parse import quote

if TYPE_CHECKING:
    from harness_control.client import AsyncHarnessClient, HarnessClient


class _UnsetType:
    """Sentinel distinguishing omitted optional fields from explicit None."""

    def __repr__(self) -> str:
        return "UNSET"


UNSET: Final[_UnsetType] = _UnsetType()


def quote_segment(value: str) -> str:
    """Percent-encode a single URL path segment."""
    return quote(value, safe="")


def format_rfc3339(value: datetime | str) -> str:
    """Serialize a datetime or ISO string as RFC3339 for Go time.Time parsing."""
    if isinstance(value, str):
        return value
    if value.tzinfo is None:
        value = value.replace(tzinfo=timezone.utc)
    return value.isoformat().replace("+00:00", "Z")


def clean_params(params: dict[str, Any]) -> dict[str, str]:
    """Drop None/empty query values and coerce booleans/numbers to Go-friendly strings."""
    cleaned: dict[str, str] = {}
    for key, val in params.items():
        if val is None:
            continue
        if isinstance(val, bool):
            cleaned[key] = "true" if val else "false"
        elif isinstance(val, datetime):
            cleaned[key] = format_rfc3339(val)
        else:
            text = str(val).strip()
            if text != "":
                cleaned[key] = text
    return cleaned


class SyncResource:
    """Base class for synchronous domain sub-clients."""

    def __init__(self, client: HarnessClient) -> None:
        self._client = client


class AsyncResource:
    """Base class for asynchronous domain sub-clients."""

    def __init__(self, client: AsyncHarnessClient) -> None:
        self._client = client
