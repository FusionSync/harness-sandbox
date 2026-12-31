"""Synchronous and asynchronous HTTP clients for harness-control v2."""

from __future__ import annotations

from types import TracebackType
from typing import Any

import httpx

from harness_control.errors import raise_for_response
from harness_control.models import HealthStatus
from harness_control.resources.auth import AsyncAuthResource, AuthResource
from harness_control.resources.connections import AsyncConnectionsResource, ConnectionsResource
from harness_control.resources.instances import AsyncInstancesResource, InstancesResource
from harness_control.resources.nodes import AsyncNodesResource, NodesResource
from harness_control.resources.policies import AsyncPoliciesResource, PoliciesResource
from harness_control.resources.relays import AsyncRelaysResource, RelaysResource
from harness_control.resources.users import AsyncUsersResource, UsersResource

DEFAULT_TIMEOUT = 30.0
DEFAULT_ACCEPT_LANGUAGE = "en-US"


class _BaseClient:
    """Shared configuration and header construction for sync/async clients."""

    def __init__(
        self,
        base_url: str,
        *,
        token: str | None = None,
        accept_language: str | None = DEFAULT_ACCEPT_LANGUAGE,
        timeout: float | httpx.Timeout = DEFAULT_TIMEOUT,
    ) -> None:
        cleaned = base_url.strip().rstrip("/")
        if not cleaned:
            raise ValueError("base_url must be a non-empty URL")
        self._base_url = cleaned
        self._token = token
        self._accept_language = accept_language
        self._timeout = timeout

    @property
    def base_url(self) -> str:
        """Configured control-plane base URL without a trailing slash."""
        return self._base_url

    @property
    def token(self) -> str | None:
        """Current Bearer JWT token attached to authenticated requests."""
        return self._token

    def set_token(self, token: str | None) -> None:
        """Set or clear the Bearer JWT used for authenticated requests."""
        self._token = token.strip() if isinstance(token, str) and token.strip() else None

    @property
    def accept_language(self) -> str | None:
        """Default Accept-Language header sent on API requests."""
        return self._accept_language

    def set_accept_language(self, accept_language: str | None) -> None:
        """Update the default Accept-Language header (e.g., 'en-US' or 'zh-CN')."""
        self._accept_language = accept_language

    def _build_headers(
        self,
        *,
        auth: bool = True,
        accept_language: str | None = None,
        extra_headers: dict[str, str] | None = None,
    ) -> dict[str, str]:
        headers: dict[str, str] = {"Accept": "application/json"}
        lang = accept_language if accept_language is not None else self._accept_language
        if lang:
            headers["Accept-Language"] = lang
        if auth and self._token:
            headers["Authorization"] = f"Bearer {self._token}"
        if extra_headers:
            headers.update(extra_headers)
        return headers

    @staticmethod
    def _decode_response(response: httpx.Response) -> Any:
        raise_for_response(response)
        if not response.content:
            return {}
        return response.json()


class HarnessClient(_BaseClient):
    """Synchronous client for the harness-control v2 HTTP API.

    Supports use as a context manager::

        with HarnessClient("http://127.0.0.1:8080") as client:
            auth = client.auth.login("admin", "Secret123!")
            client.set_token(auth.token)
            nodes = client.nodes.list()
    """

    def __init__(
        self,
        base_url: str,
        *,
        token: str | None = None,
        accept_language: str | None = DEFAULT_ACCEPT_LANGUAGE,
        timeout: float | httpx.Timeout = DEFAULT_TIMEOUT,
        http_client: httpx.Client | None = None,
    ) -> None:
        super().__init__(
            base_url,
            token=token,
            accept_language=accept_language,
            timeout=timeout,
        )
        self._owns_client = http_client is None
        self._http = http_client or httpx.Client(base_url=self._base_url, timeout=self._timeout)

        self.auth = AuthResource(self)
        self.users = UsersResource(self)
        self.nodes = NodesResource(self)
        self.relays = RelaysResource(self)
        self.connections = ConnectionsResource(self)
        self.instances = InstancesResource(self)
        self.policies = PoliciesResource(self)

    def __enter__(self) -> HarnessClient:
        return self

    def __exit__(
        self,
        exc_type: type[BaseException] | None,
        exc: BaseException | None,
        tb: TracebackType | None,
    ) -> None:
        self.close()

    def close(self) -> None:
        """Close the underlying httpx.Client if owned by this HarnessClient."""
        if self._owns_client:
            self._http.close()

    def healthz(self) -> HealthStatus:
        """GET /healthz — unauthenticated liveness check."""
        data = self._request("GET", "/healthz", auth=False)
        return HealthStatus.model_validate(data)

    def readyz(self, *, accept_language: str | None = None) -> HealthStatus:
        """GET /readyz — unauthenticated readiness check."""
        data = self._request("GET", "/readyz", auth=False, accept_language=accept_language)
        return HealthStatus.model_validate(data)

    def _request(
        self,
        method: str,
        path: str,
        *,
        params: dict[str, str] | None = None,
        json: Any = None,
        auth: bool = True,
        accept_language: str | None = None,
        headers: dict[str, str] | None = None,
    ) -> Any:
        url = path if path.startswith(("http://", "https://")) else f"{self._base_url}{path}"
        response = self._http.request(
            method,
            url,
            params=params or None,
            json=json,
            headers=self._build_headers(
                auth=auth,
                accept_language=accept_language,
                extra_headers=headers,
            ),
        )
        return self._decode_response(response)


class AsyncHarnessClient(_BaseClient):
    """Asynchronous client for the harness-control v2 HTTP API.

    Supports use as an async context manager::

        async with AsyncHarnessClient("http://127.0.0.1:8080") as client:
            auth = await client.auth.login("admin", "Secret123!")
            client.set_token(auth.token)
            nodes = await client.nodes.list()
    """

    def __init__(
        self,
        base_url: str,
        *,
        token: str | None = None,
        accept_language: str | None = DEFAULT_ACCEPT_LANGUAGE,
        timeout: float | httpx.Timeout = DEFAULT_TIMEOUT,
        http_client: httpx.AsyncClient | None = None,
    ) -> None:
        super().__init__(
            base_url,
            token=token,
            accept_language=accept_language,
            timeout=timeout,
        )
        self._owns_client = http_client is None
        self._http = http_client or httpx.AsyncClient(
            base_url=self._base_url, timeout=self._timeout
        )

        self.auth = AsyncAuthResource(self)
        self.users = AsyncUsersResource(self)
        self.nodes = AsyncNodesResource(self)
        self.relays = AsyncRelaysResource(self)
        self.connections = AsyncConnectionsResource(self)
        self.instances = AsyncInstancesResource(self)
        self.policies = AsyncPoliciesResource(self)

    async def __aenter__(self) -> AsyncHarnessClient:
        return self

    async def __aexit__(
        self,
        exc_type: type[BaseException] | None,
        exc: BaseException | None,
        tb: TracebackType | None,
    ) -> None:
        await self.aclose()

    async def aclose(self) -> None:
        """Close the underlying httpx.AsyncClient if owned by this AsyncHarnessClient."""
        if self._owns_client:
            await self._http.aclose()

    async def healthz(self) -> HealthStatus:
        """GET /healthz — unauthenticated liveness check."""
        data = await self._request("GET", "/healthz", auth=False)
        return HealthStatus.model_validate(data)

    async def readyz(self, *, accept_language: str | None = None) -> HealthStatus:
        """GET /readyz — unauthenticated readiness check."""
        data = await self._request("GET", "/readyz", auth=False, accept_language=accept_language)
        return HealthStatus.model_validate(data)

    async def _request(
        self,
        method: str,
        path: str,
        *,
        params: dict[str, str] | None = None,
        json: Any = None,
        auth: bool = True,
        accept_language: str | None = None,
        headers: dict[str, str] | None = None,
    ) -> Any:
        url = path if path.startswith(("http://", "https://")) else f"{self._base_url}{path}"
        response = await self._http.request(
            method,
            url,
            params=params or None,
            json=json,
            headers=self._build_headers(
                auth=auth,
                accept_language=accept_language,
                extra_headers=headers,
            ),
        )
        return self._decode_response(response)
