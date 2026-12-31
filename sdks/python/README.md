# harness-control-sdk (Python)

Strongly typed synchronous and asynchronous Python SDK for the **`harness-control` v2** HTTP API.

Built on [`httpx`](https://www.python-httpx.org/) and [`pydantic` v2](https://docs.pydantic.dev/), the SDK fits naturally into FastAPI, Django, CLI tools, and async background workers.

## Features

- **Sync & Async Clients**: `HarnessClient` and `AsyncHarnessClient` with context manager support (`with` / `async with`) and optional custom `httpx.Client` / `httpx.AsyncClient` injection.
- **Full 7-Domain Parity**: 1:1 coverage with `harness-control` Gin routes and `api/openapi/control-v1.yaml` (`auth`, `users`, `nodes`, `relays`, `connections`, `instances`, `policies`).
- **Pydantic v2 Models**: Full type annotations (`py.typed`), camelCase wire aliases, and snake_case Python attributes.
- **Typed Error Hierarchy**: `HarnessAPIError` plus status-mapped subclasses (`ValidationError`, `AuthenticationError`, `PermissionDeniedError`, `NotFoundError`, `ConflictError`).
- **First-Class Localization**: Configurable default `accept_language` (`en-US` / `zh-CN`) with per-call overrides.

## Installation

```bash
pip install -e sdks/python
# With test dependencies:
pip install -e "sdks/python[dev]"
```

## Quick Start (Synchronous)

```python
from harness_control import HarnessClient, InstanceLimits, InstanceSpec

with HarnessClient("http://127.0.0.1:8080", accept_language="en-US") as client:
    status = client.auth.setup_status()
    if not status.initialized:
        session = client.auth.setup("admin", "ChangeMe123!", display_name="Platform Admin")
    else:
        session = client.auth.login("admin", "ChangeMe123!")

    client.set_token(session.token)

    me = client.auth.me()
    print(f"Signed in as {me.display_name} ({me.platform_role})")

    # Create a suspended sandbox_slot instance
    inst = client.instances.create(
        provider="sandbox_slot",
        desired_state="running",
        spec=InstanceSpec(
            limits=InstanceLimits(cpu_milli=2000, memory_mib=2048, pids=256),
            idle_suspend_seconds=1800,
        ),
        start_now=False,
    )
    print("Proxy URL:", client.instances.proxy_url(inst.id, "healthz"))

    # Manage policy rules (including PATCH /v1/policies/:id)
    rule = client.policies.create(
        domain="dsh",
        subject_type="user",
        subject_id=me.id,
        resource_type="node",
        resource_id="*",
        action="route:sidebar/files/read",
        effect="allow",
        conditions={"readonly": True},
    )
    updated = client.policies.update(rule.id, effect="deny", conditions=None)
    print("Updated rule effect:", updated.effect)
```

## Quick Start (Asynchronous / FastAPI)

```python
import asyncio
from harness_control import AsyncHarnessClient, NotFoundError


async def main() -> None:
    async with AsyncHarnessClient("http://127.0.0.1:8080") as client:
        session = await client.auth.login("admin", "ChangeMe123!")
        client.set_token(session.token)

        relays = await client.relays.list(enabled=True)
        hosts = await client.instances.list_hosts()
        capabilities = await client.policies.list_capabilities(accept_language="zh-CN")
        print(f"Relays: {len(relays)}, Hosts: {len(hosts)}, Domains: {len(capabilities)}")

        try:
            await client.nodes.get("00000000-0000-0000-0000-000000000000")
        except NotFoundError as exc:
            print(f"Expected 404 ({exc.code}): {exc.message}")


asyncio.run(main())
```

## Error Handling

All non-2xx responses raise `HarnessAPIError` (or a specific subclass):

| HTTP Status | Exception Class |
|---|---|
| `400`, `422` | `ValidationError` |
| `401` | `AuthenticationError` |
| `403` | `PermissionDeniedError` |
| `404` | `NotFoundError` |
| `409` | `ConflictError` |
| Other `4xx`/`5xx` | `HarnessAPIError` |

Each exception exposes `.status_code`, `.code`, `.message`, and `.body`.

## Resource Coverage

- `client.healthz()`, `client.readyz()`
- `client.auth`: `setup_status`, `setup`, `login`, `me`, `change_password`
- `client.users`: `list`, `create`, `get`, `update`, `reset_password`, `upsert_external`
- `client.nodes`: `list`, `get`, `update`, `archive`, `start_pairing`, `exchange_pairing`
- `client.relays`: `list`, `create`, `update`, `delete`
- `client.connections`: `list`, `report`
- `client.instances`: `list`, `create`, `get`, `delete`, `start`, `suspend`, `stop`, `proxy_url`, `list_hosts`, `register_host`, `heartbeat_host`
- `client.policies`: `list`, `create`, `update`, `delete`, `list_capabilities`, `register_capability`, `issue_ticket`

## Running Tests

```bash
# Unit tests (no running server required)
pytest sdks/python/tests/test_unit.py

# Full suite including live E2E against a compiled harness-control binary
HARNESS_CONTROL_BIN=/path/to/harness-control pytest sdks/python/tests
```
