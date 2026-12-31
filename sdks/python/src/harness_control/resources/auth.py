"""Auth resource sub-client (/v1/auth/*)."""

from __future__ import annotations

from typing import Any

from harness_control.models import AuthTokenResponse, OkResponse, SetupStatus, User
from harness_control.resources._base import AsyncResource, SyncResource


def _setup_payload(username: str, password: str, display_name: str | None) -> dict[str, Any]:
    payload: dict[str, Any] = {"username": username, "password": password}
    if display_name is not None:
        payload["displayName"] = display_name
    return payload


class AuthResource(SyncResource):
    """Synchronous client for standalone authentication endpoints."""

    def setup_status(self, *, accept_language: str | None = None) -> SetupStatus:
        """GET /v1/auth/setup-status — check whether initial admin has been created."""
        data = self._client._request(
            "GET",
            "/v1/auth/setup-status",
            auth=False,
            accept_language=accept_language,
        )
        return SetupStatus.model_validate(data)

    def setup(
        self,
        username: str,
        password: str,
        *,
        display_name: str | None = None,
        accept_language: str | None = None,
    ) -> AuthTokenResponse:
        """POST /v1/auth/setup — initialize the first local admin user."""
        data = self._client._request(
            "POST",
            "/v1/auth/setup",
            json=_setup_payload(username, password, display_name),
            auth=False,
            accept_language=accept_language,
        )
        return AuthTokenResponse.model_validate(data)

    def login(
        self,
        username: str,
        password: str,
        *,
        accept_language: str | None = None,
    ) -> AuthTokenResponse:
        """POST /v1/auth/login — authenticate a local user with username and password."""
        data = self._client._request(
            "POST",
            "/v1/auth/login",
            json={"username": username, "password": password},
            auth=False,
            accept_language=accept_language,
        )
        return AuthTokenResponse.model_validate(data)

    def me(self, *, accept_language: str | None = None) -> User:
        """GET /v1/auth/me — retrieve the authenticated user profile."""
        data = self._client._request(
            "GET",
            "/v1/auth/me",
            accept_language=accept_language,
        )
        return User.model_validate(data)

    def change_password(
        self,
        old_password: str,
        new_password: str,
        *,
        accept_language: str | None = None,
    ) -> OkResponse:
        """PUT /v1/auth/password — change the current local user's password."""
        data = self._client._request(
            "PUT",
            "/v1/auth/password",
            json={"oldPassword": old_password, "newPassword": new_password},
            accept_language=accept_language,
        )
        return OkResponse.model_validate(data)


class AsyncAuthResource(AsyncResource):
    """Asynchronous client for standalone authentication endpoints."""

    async def setup_status(self, *, accept_language: str | None = None) -> SetupStatus:
        """GET /v1/auth/setup-status — check whether initial admin has been created."""
        data = await self._client._request(
            "GET",
            "/v1/auth/setup-status",
            auth=False,
            accept_language=accept_language,
        )
        return SetupStatus.model_validate(data)

    async def setup(
        self,
        username: str,
        password: str,
        *,
        display_name: str | None = None,
        accept_language: str | None = None,
    ) -> AuthTokenResponse:
        """POST /v1/auth/setup — initialize the first local admin user."""
        data = await self._client._request(
            "POST",
            "/v1/auth/setup",
            json=_setup_payload(username, password, display_name),
            auth=False,
            accept_language=accept_language,
        )
        return AuthTokenResponse.model_validate(data)

    async def login(
        self,
        username: str,
        password: str,
        *,
        accept_language: str | None = None,
    ) -> AuthTokenResponse:
        """POST /v1/auth/login — authenticate a local user with username and password."""
        data = await self._client._request(
            "POST",
            "/v1/auth/login",
            json={"username": username, "password": password},
            auth=False,
            accept_language=accept_language,
        )
        return AuthTokenResponse.model_validate(data)

    async def me(self, *, accept_language: str | None = None) -> User:
        """GET /v1/auth/me — retrieve the authenticated user profile."""
        data = await self._client._request(
            "GET",
            "/v1/auth/me",
            accept_language=accept_language,
        )
        return User.model_validate(data)

    async def change_password(
        self,
        old_password: str,
        new_password: str,
        *,
        accept_language: str | None = None,
    ) -> OkResponse:
        """PUT /v1/auth/password — change the current local user's password."""
        data = await self._client._request(
            "PUT",
            "/v1/auth/password",
            json={"oldPassword": old_password, "newPassword": new_password},
            accept_language=accept_language,
        )
        return OkResponse.model_validate(data)
