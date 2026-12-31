"""Users resource sub-client (/v1/users/*)."""

from __future__ import annotations

from typing import Any

from harness_control.models import OkResponse, PlatformRole, User, UserStatus
from harness_control.resources._base import (
    AsyncResource,
    SyncResource,
    clean_params,
    quote_segment,
)


def _create_user_payload(
    username: str,
    password: str,
    display_name: str | None,
    platform_role: PlatformRole | None,
    extra: dict[str, Any] | None,
) -> dict[str, Any]:
    payload: dict[str, Any] = {"username": username, "password": password}
    if display_name is not None:
        payload["displayName"] = display_name
    if platform_role is not None:
        payload["platformRole"] = platform_role
    if extra is not None:
        payload["extra"] = extra
    return payload


def _update_user_payload(
    display_name: str | None,
    platform_role: PlatformRole | None,
    status: UserStatus | None,
    extra: dict[str, Any] | None,
) -> dict[str, Any]:
    payload: dict[str, Any] = {}
    if display_name is not None:
        payload["displayName"] = display_name
    if platform_role is not None:
        payload["platformRole"] = platform_role
    if status is not None:
        payload["status"] = status
    if extra is not None:
        payload["extra"] = extra
    return payload


def _upsert_external_payload(
    auth_provider: str,
    auth_subject: str,
    username: str | None,
    display_name: str | None,
    platform_role: PlatformRole | None,
    status: UserStatus | None,
    extra: dict[str, Any] | None,
) -> dict[str, Any]:
    payload: dict[str, Any] = {
        "authProvider": auth_provider,
        "authSubject": auth_subject,
    }
    if username is not None:
        payload["username"] = username
    if display_name is not None:
        payload["displayName"] = display_name
    if platform_role is not None:
        payload["platformRole"] = platform_role
    if status is not None:
        payload["status"] = status
    if extra is not None:
        payload["extra"] = extra
    return payload


class UsersResource(SyncResource):
    """Synchronous client for user management and external shadow sync."""

    def list(
        self,
        *,
        status: UserStatus | None = None,
        auth_provider: str | None = None,
        q: str | None = None,
        accept_language: str | None = None,
    ) -> list[User]:
        """GET /v1/users — list users (admin only)."""
        data = self._client._request(
            "GET",
            "/v1/users",
            params=clean_params({"status": status, "auth_provider": auth_provider, "q": q}),
            accept_language=accept_language,
        )
        return [User.model_validate(item) for item in (data.get("users") or [])]

    def create(
        self,
        username: str,
        password: str,
        *,
        display_name: str | None = None,
        platform_role: PlatformRole | None = None,
        extra: dict[str, Any] | None = None,
        accept_language: str | None = None,
    ) -> User:
        """POST /v1/users — create a local user (admin only)."""
        data = self._client._request(
            "POST",
            "/v1/users",
            json=_create_user_payload(username, password, display_name, platform_role, extra),
            accept_language=accept_language,
        )
        return User.model_validate(data)

    def get(self, user_id: str, *, accept_language: str | None = None) -> User:
        """GET /v1/users/{id} — fetch user details by UUID."""
        data = self._client._request(
            "GET",
            f"/v1/users/{quote_segment(user_id)}",
            accept_language=accept_language,
        )
        return User.model_validate(data)

    def update(
        self,
        user_id: str,
        *,
        display_name: str | None = None,
        platform_role: PlatformRole | None = None,
        status: UserStatus | None = None,
        extra: dict[str, Any] | None = None,
        accept_language: str | None = None,
    ) -> User:
        """PATCH /v1/users/{id} — update profile, role, status, or extra metadata."""
        data = self._client._request(
            "PATCH",
            f"/v1/users/{quote_segment(user_id)}",
            json=_update_user_payload(display_name, platform_role, status, extra),
            accept_language=accept_language,
        )
        return User.model_validate(data)

    def reset_password(
        self,
        user_id: str,
        new_password: str,
        *,
        accept_language: str | None = None,
    ) -> OkResponse:
        """POST /v1/users/{id}/reset-password — reset a local user's password (admin only)."""
        data = self._client._request(
            "POST",
            f"/v1/users/{quote_segment(user_id)}/reset-password",
            json={"newPassword": new_password},
            accept_language=accept_language,
        )
        return OkResponse.model_validate(data)

    def upsert_external(
        self,
        auth_provider: str,
        auth_subject: str,
        *,
        username: str | None = None,
        display_name: str | None = None,
        platform_role: PlatformRole | None = None,
        status: UserStatus | None = None,
        extra: dict[str, Any] | None = None,
        accept_language: str | None = None,
    ) -> User:
        """PUT /v1/users/external — idempotently sync an external identity shadow user."""
        data = self._client._request(
            "PUT",
            "/v1/users/external",
            json=_upsert_external_payload(
                auth_provider,
                auth_subject,
                username,
                display_name,
                platform_role,
                status,
                extra,
            ),
            accept_language=accept_language,
        )
        return User.model_validate(data)


class AsyncUsersResource(AsyncResource):
    """Asynchronous client for user management and external shadow sync."""

    async def list(
        self,
        *,
        status: UserStatus | None = None,
        auth_provider: str | None = None,
        q: str | None = None,
        accept_language: str | None = None,
    ) -> list[User]:
        """GET /v1/users — list users (admin only)."""
        data = await self._client._request(
            "GET",
            "/v1/users",
            params=clean_params({"status": status, "auth_provider": auth_provider, "q": q}),
            accept_language=accept_language,
        )
        return [User.model_validate(item) for item in (data.get("users") or [])]

    async def create(
        self,
        username: str,
        password: str,
        *,
        display_name: str | None = None,
        platform_role: PlatformRole | None = None,
        extra: dict[str, Any] | None = None,
        accept_language: str | None = None,
    ) -> User:
        """POST /v1/users — create a local user (admin only)."""
        data = await self._client._request(
            "POST",
            "/v1/users",
            json=_create_user_payload(username, password, display_name, platform_role, extra),
            accept_language=accept_language,
        )
        return User.model_validate(data)

    async def get(self, user_id: str, *, accept_language: str | None = None) -> User:
        """GET /v1/users/{id} — fetch user details by UUID."""
        data = await self._client._request(
            "GET",
            f"/v1/users/{quote_segment(user_id)}",
            accept_language=accept_language,
        )
        return User.model_validate(data)

    async def update(
        self,
        user_id: str,
        *,
        display_name: str | None = None,
        platform_role: PlatformRole | None = None,
        status: UserStatus | None = None,
        extra: dict[str, Any] | None = None,
        accept_language: str | None = None,
    ) -> User:
        """PATCH /v1/users/{id} — update profile, role, status, or extra metadata."""
        data = await self._client._request(
            "PATCH",
            f"/v1/users/{quote_segment(user_id)}",
            json=_update_user_payload(display_name, platform_role, status, extra),
            accept_language=accept_language,
        )
        return User.model_validate(data)

    async def reset_password(
        self,
        user_id: str,
        new_password: str,
        *,
        accept_language: str | None = None,
    ) -> OkResponse:
        """POST /v1/users/{id}/reset-password — reset a local user's password (admin only)."""
        data = await self._client._request(
            "POST",
            f"/v1/users/{quote_segment(user_id)}/reset-password",
            json={"newPassword": new_password},
            accept_language=accept_language,
        )
        return OkResponse.model_validate(data)

    async def upsert_external(
        self,
        auth_provider: str,
        auth_subject: str,
        *,
        username: str | None = None,
        display_name: str | None = None,
        platform_role: PlatformRole | None = None,
        status: UserStatus | None = None,
        extra: dict[str, Any] | None = None,
        accept_language: str | None = None,
    ) -> User:
        """PUT /v1/users/external — idempotently sync an external identity shadow user."""
        data = await self._client._request(
            "PUT",
            "/v1/users/external",
            json=_upsert_external_payload(
                auth_provider,
                auth_subject,
                username,
                display_name,
                platform_role,
                status,
                extra,
            ),
            accept_language=accept_language,
        )
        return User.model_validate(data)
