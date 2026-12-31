"""Unit tests for the harness-control Python SDK using httpx.MockTransport."""

from __future__ import annotations

import json
from datetime import datetime, timezone
from typing import Any

import httpx
import pytest

from harness_control import (
    AsyncHarnessClient,
    AuthenticationError,
    ConflictError,
    HarnessAPIError,
    HarnessClient,
    HostCapacity,
    InstanceLimits,
    InstanceMount,
    InstanceSpec,
    NotFoundError,
    PermissionDeniedError,
    PolicyCapability,
    RelayAuthConfig,
    ValidationError,
)

NOW_ISO = "2026-01-15T12:00:00Z"
USER_ID = "01950000-0000-7000-8000-000000000001"
NODE_ID = "01950000-0000-7000-8000-000000000002"
RELAY_ID = "01950000-0000-7000-8000-000000000003"
INSTANCE_ID = "01950000-0000-7000-8000-000000000004"
POLICY_ID = "01950000-0000-7000-8000-000000000005"
CONN_ROW_ID = "01950000-0000-7000-8000-000000000006"


def _sample_user(username: str = "admin", role: str = "admin") -> dict[str, Any]:
    return {
        "id": USER_ID,
        "authProvider": "local",
        "authSubject": username,
        "username": username,
        "platformRole": role,
        "displayName": "Platform Admin",
        "status": "active",
        "extra": {},
        "createdAt": NOW_ISO,
        "updatedAt": NOW_ISO,
    }


def _sample_node() -> dict[str, Any]:
    return {
        "id": NODE_ID,
        "deviceNetId": "dn_0123456789abcdef0123456789abcdef",
        "publicKey": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
        "ownerId": USER_ID,
        "displayName": "Seattle Workstation",
        "capabilities": ["terminal", "files"],
        "status": "active",
        "presence": "online",
        "bootId": "boot-1",
        "endpoints": ["/ip4/10.0.0.5/udp/4001/quic-v1"],
        "lastSeenAt": NOW_ISO,
        "extra": {"hostname": "seattle-dev"},
        "createdAt": NOW_ISO,
        "updatedAt": NOW_ISO,
    }


def _sample_relay() -> dict[str, Any]:
    return {
        "id": RELAY_ID,
        "name": "us-west-turn",
        "kind": "turn",
        "endpoint": "turn:turn.example.com:3478",
        "region": "us-west-2",
        "hasAuthConfig": True,
        "weight": 100,
        "enabled": True,
        "extra": {},
        "createdAt": NOW_ISO,
        "updatedAt": NOW_ISO,
    }


def _sample_connection() -> dict[str, Any]:
    return {
        "id": CONN_ROW_ID,
        "startedAt": NOW_ISO,
        "connectionId": "conn-abc",
        "srcNodeId": NODE_ID,
        "srcOwnerId": USER_ID,
        "dstNodeId": NODE_ID,
        "dstOwnerId": USER_ID,
        "capability": "dsh",
        "pathKind": "p2p",
        "relayEndpoint": "",
        "rttMs": 14,
        "status": "active",
        "closeReason": "",
    }


def _sample_instance(phase: str = "suspended") -> dict[str, Any]:
    return {
        "id": INSTANCE_ID,
        "ownerId": USER_ID,
        "nodeId": NODE_ID,
        "provider": "sandbox_slot",
        "providerRef": "host-1:slot-0",
        "desiredState": "running",
        "phase": phase,
        "leaseEpoch": 2,
        "spec": {
            "limits": {"cpu_milli": 2000, "memory_mib": 2048, "pids": 256},
            "mounts": [
                {
                    "name": "workspace",
                    "source": "/data/ws",
                    "target": "/home/sandbox/workspace",
                    "read_only": False,
                }
            ],
            "idle_suspend_seconds": 900,
        },
        "tunnelBase": f"http://control.example.com/v1/instances/{INSTANCE_ID}/proxy",
        "extra": {},
        "createdAt": NOW_ISO,
        "updatedAt": NOW_ISO,
    }


def _sample_policy(effect: str = "allow") -> dict[str, Any]:
    return {
        "id": POLICY_ID,
        "source": "admin",
        "domain": "dsh",
        "subjectType": "user",
        "subjectId": USER_ID,
        "resourceType": "node",
        "resourceId": NODE_ID,
        "action": "route:sidebar/files/read",
        "effect": effect,
        "conditions": {"readonly": True},
        "expiresAt": None,
        "extra": {"reason": "audit"},
        "createdAt": NOW_ISO,
        "updatedAt": NOW_ISO,
    }


def test_sync_all_domains_and_headers() -> None:
    captured: list[httpx.Request] = []

    def handler(req: httpx.Request) -> httpx.Response:
        captured.append(req)
        path = req.url.path
        method = req.method

        if method == "GET" and path == "/healthz":
            return httpx.Response(200, json={"status": "ok"})
        if method == "GET" and path == "/readyz":
            return httpx.Response(200, json={"status": "ready"})
        if method == "GET" and path == "/v1/auth/setup-status":
            return httpx.Response(200, json={"initialized": False})
        if method == "POST" and path == "/v1/auth/setup":
            return httpx.Response(
                201, json={"token": "tok-setup", "expiresAt": NOW_ISO, "user": _sample_user()}
            )
        if method == "POST" and path == "/v1/auth/login":
            return httpx.Response(
                200, json={"token": "tok-login", "expiresAt": NOW_ISO, "user": _sample_user()}
            )
        if method == "GET" and path == "/v1/auth/me":
            return httpx.Response(200, json=_sample_user())
        if method == "PUT" and path == "/v1/auth/password":
            return httpx.Response(200, json={"ok": True})

        if method == "GET" and path == "/v1/users":
            return httpx.Response(200, json={"users": [_sample_user()]})
        if method == "POST" and path == "/v1/users":
            return httpx.Response(201, json=_sample_user("alice", "member"))
        if method == "GET" and path == f"/v1/users/{USER_ID}":
            return httpx.Response(200, json=_sample_user())
        if method == "PATCH" and path == f"/v1/users/{USER_ID}":
            return httpx.Response(200, json=_sample_user())
        if method == "POST" and path == f"/v1/users/{USER_ID}/reset-password":
            return httpx.Response(200, json={"ok": True})
        if method == "PUT" and path == "/v1/users/external":
            return httpx.Response(200, json=_sample_user("oidc-bob", "member"))

        if method == "GET" and path == "/v1/nodes":
            return httpx.Response(200, json={"nodes": [_sample_node()]})
        if method == "GET" and path == f"/v1/nodes/{NODE_ID}":
            return httpx.Response(200, json=_sample_node())
        if method == "PATCH" and path == f"/v1/nodes/{NODE_ID}":
            return httpx.Response(200, json=_sample_node())
        if method == "POST" and path == f"/v1/nodes/{NODE_ID}/archive":
            archived = _sample_node()
            archived["status"] = "archived"
            return httpx.Response(200, json=archived)
        if method == "POST" and path == "/v1/pair/start":
            return httpx.Response(200, json={"code": "ABCD-EFGH", "expiresAt": NOW_ISO})
        if method == "POST" and path == "/v1/pair/exchange":
            return httpx.Response(
                200,
                json={
                    "token": "node-jwt",
                    "tenantId": "default",
                    "userId": USER_ID,
                    "subject": "desktop-1",
                    "expiresAt": NOW_ISO,
                },
            )

        if method == "GET" and path == "/v1/relays":
            return httpx.Response(200, json={"relays": [_sample_relay()]})
        if method == "POST" and path == "/v1/relays":
            return httpx.Response(201, json=_sample_relay())
        if method == "PATCH" and path == f"/v1/relays/{RELAY_ID}":
            return httpx.Response(200, json=_sample_relay())
        if method == "DELETE" and path == f"/v1/relays/{RELAY_ID}":
            return httpx.Response(200, json={"ok": True})

        if method == "GET" and path == "/v1/connections":
            return httpx.Response(200, json={"connections": [_sample_connection()], "total": 1})
        if method == "POST" and path == "/v1/connections/report":
            return httpx.Response(201, json=_sample_connection())

        if method == "GET" and path == "/v1/instances":
            return httpx.Response(200, json={"instances": [_sample_instance()]})
        if method == "POST" and path == "/v1/instances":
            return httpx.Response(201, json=_sample_instance())
        if method == "GET" and path == f"/v1/instances/{INSTANCE_ID}":
            return httpx.Response(200, json=_sample_instance())
        if method == "POST" and path == f"/v1/instances/{INSTANCE_ID}/start":
            return httpx.Response(200, json=_sample_instance("running"))
        if method == "POST" and path == f"/v1/instances/{INSTANCE_ID}/suspend":
            return httpx.Response(200, json=_sample_instance("suspended"))
        if method == "POST" and path == f"/v1/instances/{INSTANCE_ID}/stop":
            return httpx.Response(200, json=_sample_instance("stopped"))
        if method == "DELETE" and path == f"/v1/instances/{INSTANCE_ID}":
            return httpx.Response(200, json={"ok": True})
        if method == "GET" and path == "/v1/hosts":
            return httpx.Response(
                200,
                json={
                    "hosts": [
                        {
                            "hostId": "host-1",
                            "baseUrl": "http://127.0.0.1:9000",
                            "provider": "sandbox_slot",
                            "draining": False,
                            "capacity": {"slotsTotal": 8, "slotsUsed": 2, "slotsWarm": 1, "activeTurns": 0, "draining": False},
                            "memoryUsedMib": 1024,
                            "memoryCapMib": 8192,
                            "lastHeartbeat": NOW_ISO,
                        }
                    ]
                },
            )
        if method == "POST" and path in {"/v1/hosts/register", "/v1/hosts/heartbeat"}:
            return httpx.Response(
                200,
                json={
                    "hostId": "host-1",
                    "baseUrl": "http://127.0.0.1:9000",
                    "provider": "sandbox_slot",
                    "draining": False,
                    "capacity": {"slotsTotal": 8, "slotsUsed": 2, "slotsWarm": 1, "activeTurns": 0, "draining": False},
                    "memoryUsedMib": 1024,
                    "memoryCapMib": 8192,
                    "lastHeartbeat": NOW_ISO,
                },
            )

        if method == "GET" and path == "/v1/policies":
            return httpx.Response(200, json={"policies": [_sample_policy()]})
        if method == "POST" and path == "/v1/policies":
            return httpx.Response(200, json=_sample_policy())
        if method == "PATCH" and path == f"/v1/policies/{POLICY_ID}":
            return httpx.Response(200, json=_sample_policy("deny"))
        if method == "DELETE" and path == f"/v1/policies/{POLICY_ID}":
            return httpx.Response(200, json={"ok": True})
        if method == "GET" and path == "/v1/policy/capabilities":
            return httpx.Response(
                200,
                json={
                    "domains": [
                        {
                            "domain": "mesh",
                            "description": "Mesh networking",
                            "capabilities": [{"action": "connect", "label": "Connect Peer"}],
                        }
                    ]
                },
            )
        if method == "POST" and path == "/v1/policy/capabilities":
            return httpx.Response(
                200,
                json={
                    "domain": "ci_runner",
                    "description": "CI Runner",
                    "capabilities": [{"action": "job:run", "label": "Run Job"}],
                },
            )
        if method == "POST" and path == "/v1/policy/ticket":
            return httpx.Response(
                200,
                json={
                    "ticket": "eyJ.ticket.sig",
                    "publicKey": "cHVia2V5",
                    "claims": {
                        "domain": "dsh",
                        "node_id": NODE_ID,
                        "owner_id": USER_ID,
                        "is_owner": True,
                        "allow": ["route:sidebar/files/read"],
                        "deny": [],
                    },
                },
            )

        return httpx.Response(404, json={"code": "not_found", "message": f"unexpected {method} {path}"})

    transport = httpx.MockTransport(handler)
    http_client = httpx.Client(transport=transport)
    with HarnessClient(
        "http://control.example.com/",
        accept_language="en-US",
        http_client=http_client,
    ) as client:
        assert client.healthz().status == "ok"
        assert client.readyz().status == "ready"
        assert client.auth.setup_status().initialized is False

        setup_res = client.auth.setup("admin", "Secret123!", display_name="Platform Admin")
        assert setup_res.token == "tok-setup"

        login_res = client.auth.login("admin", "Secret123!")
        client.set_token(login_res.token)
        assert client.token == "tok-login"
        assert client.auth.me(accept_language="zh-CN").id == USER_ID
        assert client.auth.change_password("Secret123!", "NewSecret123!").ok is True

        # Verify Accept-Language per-call override & Bearer token propagation
        me_req = next(r for r in captured if r.url.path == "/v1/auth/me")
        assert me_req.headers["Accept-Language"] == "zh-CN"
        assert me_req.headers["Authorization"] == "Bearer tok-login"

        # Users
        assert len(client.users.list(status="active", auth_provider="local", q="adm")) == 1
        assert client.users.create("alice", "Secret123!", platform_role="member").username == "alice"
        assert client.users.get(USER_ID).id == USER_ID
        assert client.users.update(USER_ID, display_name="Updated Admin", status="active").id == USER_ID
        assert client.users.reset_password(USER_ID, "Reset123!").ok is True
        assert client.users.upsert_external("oidc", "sub-1", display_name="Bob").username == "oidc-bob"

        # Nodes & Pairing
        nodes = client.nodes.list(status="active", ids=[NODE_ID], owner_id=USER_ID)
        assert len(nodes) == 1 and nodes[0].id == NODE_ID
        nodes_req = next(r for r in captured if r.url.path == "/v1/nodes")
        assert nodes_req.url.params["ids"] == NODE_ID
        assert nodes_req.url.params["owner_id"] == USER_ID
        assert client.nodes.get(NODE_ID).display_name == "Seattle Workstation"
        assert client.nodes.update(NODE_ID, display_name="Renamed", capabilities=["terminal"]).id == NODE_ID
        assert client.nodes.archive(NODE_ID).status == "archived"
        pair = client.nodes.start_pairing(ttl_seconds=120)
        assert pair.code == "ABCD-EFGH"
        exchanged = client.nodes.exchange_pairing(pair.code, node_id="desktop-1", ttl_seconds=3600)
        assert exchanged.token == "node-jwt"
        exchange_req = next(r for r in captured if r.url.path == "/v1/pair/exchange")
        assert "Authorization" not in exchange_req.headers

        # Relays
        assert len(client.relays.list(kind="turn", region="us-west-2", enabled=True)) == 1
        relay = client.relays.create(
            "us-west-turn",
            "turn",
            "turn:turn.example.com:3478",
            region="us-west-2",
            auth_config=RelayAuthConfig(shared_secret="s3cr3t"),
            weight=100,
            enabled=True,
        )
        assert relay.has_auth_config is True
        assert client.relays.update(RELAY_ID, enabled=False).id == RELAY_ID
        assert client.relays.delete(RELAY_ID).ok is True

        # Connections
        conn_list = client.connections.list(
            status="active",
            path_kind="p2p",
            node_id=NODE_ID,
            from_time=datetime(2026, 1, 1, tzinfo=timezone.utc),
            limit=20,
            offset=0,
        )
        assert conn_list.total == 1 and len(conn_list.connections) == 1
        reported = client.connections.report(
            src_node_id=NODE_ID,
            dst_node_id=NODE_ID,
            path_kind="p2p",
            status="active",
            rtt_ms=14,
            capability="dsh",
        )
        assert reported.rtt_ms == 14

        # Instances & Hosts
        assert len(client.instances.list(phase="suspended", provider="sandbox_slot")) == 1
        spec = InstanceSpec(
            limits=InstanceLimits(cpu_milli=2000, memory_mib=2048, pids=256),
            mounts=[InstanceMount(name="workspace", source="/data/ws", target="/home/sandbox/workspace")],
            idle_suspend_seconds=900,
        )
        inst = client.instances.create(provider="sandbox_slot", spec=spec, start_now=False)
        assert inst.id == INSTANCE_ID
        assert client.instances.get(INSTANCE_ID).id == INSTANCE_ID
        assert client.instances.start(INSTANCE_ID).phase == "running"
        assert client.instances.suspend(INSTANCE_ID).phase == "suspended"
        assert client.instances.stop(INSTANCE_ID).phase == "stopped"
        assert client.instances.delete(INSTANCE_ID).ok is True
        assert (
            client.instances.proxy_url(INSTANCE_ID, "/api/v1/ping")
            == f"http://control.example.com/v1/instances/{INSTANCE_ID}/proxy/api/v1/ping"
        )
        assert (
            client.instances.proxy_url(INSTANCE_ID)
            == f"http://control.example.com/v1/instances/{INSTANCE_ID}/proxy/"
        )
        assert len(client.instances.list_hosts()) == 1
        assert (
            client.instances.register_host(
                "host-1",
                "http://127.0.0.1:9000",
                capacity=HostCapacity(slots_total=8, slots_used=2, slots_warm=1),
            ).host_id
            == "host-1"
        )
        assert (
            client.instances.heartbeat_host(
                "host-1",
                capacity=HostCapacity(slots_total=8, slots_used=2, slots_warm=1),
                memory_used_mib=1024,
                memory_cap_mib=8192,
            ).memory_used_mib
            == 1024
        )

        # Policies (including PATCH explicit null clearing vs omitted)
        assert len(client.policies.list(domain="dsh", source="admin")) == 1
        created_pol = client.policies.create(
            domain="dsh",
            subject_type="user",
            subject_id=USER_ID,
            resource_type="node",
            resource_id=NODE_ID,
            action="route:sidebar/files/read",
            effect="allow",
            conditions={"readonly": True},
        )
        assert created_pol.id == POLICY_ID

        patched = client.policies.update(
            POLICY_ID,
            effect="deny",
            expires_at=None,
            conditions=None,
        )
        assert patched.effect == "deny"
        patch_req = next(r for r in captured if r.method == "PATCH" and r.url.path == f"/v1/policies/{POLICY_ID}")
        patch_body = json.loads(patch_req.content.decode())
        assert patch_body == {"effect": "deny", "conditions": None, "expiresAt": None}
        assert "extra" not in patch_body

        assert client.policies.delete(POLICY_ID).ok is True
        caps = client.policies.list_capabilities()
        assert caps[0].domain == "mesh"
        reg_cap = client.policies.register_capability(
            "ci_runner",
            [PolicyCapability(action="job:run", label="Run Job")],
            description="CI Runner",
        )
        assert reg_cap.domain == "ci_runner"
        ticket = client.policies.issue_ticket(NODE_ID, domain="dsh", ttl_seconds=300)
        assert ticket.ticket == "eyJ.ticket.sig"
        assert ticket.claims.is_owner is True

    # Injected client should NOT be closed by HarnessClient.__exit__
    assert not http_client.is_closed
    http_client.close()


@pytest.mark.parametrize(
    ("status_code", "expected_cls"),
    [
        (400, ValidationError),
        (401, AuthenticationError),
        (403, PermissionDeniedError),
        (404, NotFoundError),
        (409, ConflictError),
        (422, ValidationError),
        (500, HarnessAPIError),
    ],
)
def test_error_hierarchy_mapping(status_code: int, expected_cls: type[HarnessAPIError]) -> None:
    def handler(_req: httpx.Request) -> httpx.Response:
        return httpx.Response(
            status_code,
            json={"code": f"err_{status_code}", "message": f"failed with {status_code}"},
        )

    http_client = httpx.Client(transport=httpx.MockTransport(handler))
    client = HarnessClient("http://control.example.com", http_client=http_client)
    try:
        with pytest.raises(expected_cls) as exc_info:
            client.auth.me()
        err = exc_info.value
        assert err.status_code == status_code
        assert err.code == f"err_{status_code}"
        assert err.message == f"failed with {status_code}"
        assert isinstance(err.body, dict)
    finally:
        http_client.close()


async def test_async_client_context_and_overrides() -> None:
    seen_headers: list[tuple[str, str | None]] = []

    async def handler(req: httpx.Request) -> httpx.Response:
        seen_headers.append((req.url.path, req.headers.get("Accept-Language")))
        if req.url.path == "/v1/policy/capabilities":
            return httpx.Response(200, json={"domains": []})
        if req.url.path == "/v1/auth/me":
            return httpx.Response(
                401,
                json={"code": "unauthenticated", "message": "missing bearer token"},
            )
        return httpx.Response(200, json={"status": "ok"})

    async_http = httpx.AsyncClient(transport=httpx.MockTransport(handler))
    async with AsyncHarnessClient(
        "http://control.example.com",
        accept_language="en-US",
        http_client=async_http,
    ) as client:
        assert (await client.healthz()).status == "ok"
        assert await client.policies.list_capabilities(accept_language="zh-CN") == []
        with pytest.raises(AuthenticationError) as exc_info:
            await client.auth.me()
        assert exc_info.value.code == "unauthenticated"

    assert ("/v1/policy/capabilities", "zh-CN") in seen_headers
    assert ("/v1/auth/me", "en-US") in seen_headers
    assert not async_http.is_closed
    await async_http.aclose()
