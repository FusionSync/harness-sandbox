"""Typed exception hierarchy for harness-control HTTP API responses."""

from __future__ import annotations

from typing import Any

import httpx


class HarnessAPIError(Exception):
    """Base exception raised when harness-control returns a non-2xx HTTP response."""

    def __init__(
        self,
        status_code: int,
        code: str,
        message: str,
        body: Any = None,
    ) -> None:
        self.status_code = status_code
        self.code = code
        self.message = message
        self.body = body
        super().__init__(f"[{status_code} {code}] {message}")


class ValidationError(HarnessAPIError):
    """Raised on HTTP 400 Bad Request or 422 Unprocessable Entity."""


class AuthenticationError(HarnessAPIError):
    """Raised on HTTP 401 Unauthorized."""


class PermissionDeniedError(HarnessAPIError):
    """Raised on HTTP 403 Forbidden."""


class NotFoundError(HarnessAPIError):
    """Raised on HTTP 404 Not Found."""


class ConflictError(HarnessAPIError):
    """Raised on HTTP 409 Conflict."""


_STATUS_TO_ERROR: dict[int, type[HarnessAPIError]] = {
    400: ValidationError,
    401: AuthenticationError,
    403: PermissionDeniedError,
    404: NotFoundError,
    409: ConflictError,
    422: ValidationError,
}


def raise_for_response(response: httpx.Response) -> None:
    """Inspect an httpx.Response and raise the matching HarnessAPIError subclass on error."""
    if response.is_success:
        return

    body: Any = None
    code = f"http_{response.status_code}"
    message = response.reason_phrase or "Request failed"

    raw_text = response.text
    if raw_text:
        try:
            parsed = response.json()
            body = parsed
            if isinstance(parsed, dict):
                if isinstance(parsed.get("code"), str) and parsed["code"]:
                    code = parsed["code"]
                if isinstance(parsed.get("message"), str) and parsed["message"]:
                    message = parsed["message"]
        except ValueError:
            body = raw_text
            message = raw_text.strip() or message

    exc_cls = _STATUS_TO_ERROR.get(response.status_code, HarnessAPIError)
    raise exc_cls(
        status_code=response.status_code,
        code=code,
        message=message,
        body=body,
    )
