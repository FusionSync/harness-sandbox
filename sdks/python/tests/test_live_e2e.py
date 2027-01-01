"""Live E2E integration tests against a real running harness-control binary.

Set HARNESS_CONTROL_BIN=/path/to/harness-control (or HARNESS_CONTROL_URL=http://127.0.0.1:PORT)
to execute the live suite. When neither environment variable is configured, tests skip cleanly.
"""

from __future__ import annotations

import base64
import hashlib
import os
import secrets
import socket
import subprocess
import time
from collections.abc import Generator

import httpx
import pytest

from harness_control import (
    AsyncHarnessClient,
    AuthenticationError,
    ConflictError,
    HarnessClient,
    HostCapacity,
    InstanceLimits,
    InstanceSpec,
    NotFoundError,
    PermissionDeniedError,
    PolicyCapability,
    RelayAuthConfig,
)

# ---------------------------------------------------------------------------
# Minimal pure-Python RFC 8032 Ed25519 keygen + sign (zero crypto deps)
# Used only to register a live DeviceNet node in E2E tests.
# ---------------------------------------------------------------------------

_ED_P = 2**255 - 19
_ED_L = 2**252 + 27742317777372353535851937790883648493
_ED_D = (-121665 * pow(121666, _ED_P - 2, _ED_P)) % _ED_P
_ED_GY = (4 * pow(5, _ED_P - 2, _ED_P)) % _ED_P


def _ed_xrecover(y: int) -> int:
    xx = (y * y - 1) * pow(_ED_D * y * y + 1, _ED_P - 2, _ED_P) % _ED_P
    x = pow(xx, (_ED_P + 3) // 8, _ED_P)
    if (x * x - xx) % _ED_P != 0:
        x = (x * pow(2, (_ED_P - 1) // 4, _ED_P)) % _ED_P
    if x % 2 != 0:
        x = _ED_P - x
    return x


_ED_G = (_ed_xrecover(_ED_GY), _ED_GY, 1, (_ed_xrecover(_ED_GY) * _ED_GY) % _ED_P)


def _ed_add(
    p1: tuple[int, int, int, int], p2: tuple[int, int, int, int]
) -> tuple[int, int, int, int]:
    x1, y1, z1, t1 = p1
    x2, y2, z2, t2 = p2
    a = ((y1 - x1) * (y2 - x2)) % _ED_P
    b = ((y1 + x1) * (y2 + x2)) % _ED_P
    c = (2 * _ED_D * t1 * t2) % _ED_P
    d = (2 * z1 * z2) % _ED_P
    e, f, g, h = (b - a) % _ED_P, (d - c) % _ED_P, (d + c) % _ED_P, (b + a) % _ED_P
    return ((e * f) % _ED_P, (g * h) % _ED_P, (f * g) % _ED_P, (e * h) % _ED_P)


def _ed_mul(s: int, pt: tuple[int, int, int, int]) -> tuple[int, int, int, int]:
    res = (0, 1, 1, 0)
    cur = pt
    while s > 0:
        if s & 1:
            res = _ed_add(res, cur)
        cur = _ed_add(cur, cur)
        s >>= 1
    return res


def _ed_encode(pt: tuple[int, int, int, int]) -> bytes:
    x, y, z, _ = pt
    zi = pow(z, _ED_P - 2, _ED_P)
    xn, yn = (x * zi) % _ED_P, (y * zi) % _ED_P
    return (yn | ((xn & 1) << 255)).to_bytes(32, "little")


def _ed25519_keygen() -> tuple[bytes, bytes]:
    seed = secrets.token_bytes(32)
    h = hashlib.sha512(seed).digest()
    a = int.from_bytes(h[:32], "little")
    a &= (1 << 254) - 8
    a |= 1 << 254
    pub = _ed_encode(_ed_mul(a, _ED_G))
    return seed, pub


def _ed25519_sign(seed: bytes, pub: bytes, message: bytes) -> bytes:
    h = hashlib.sha512(seed).digest()
    a = int.from_bytes(h[:32], "little")
    a &= (1 << 254) - 8
    a |= 1 << 254
    r = int.from_bytes(hashlib.sha512(h[32:] + message).digest(), "little") % _ED_L
    r_enc = _ed_encode(_ed_mul(r, _ED_G))
    k = int.from_bytes(hashlib.sha512(r_enc + pub + message).digest(), "little") % _ED_L
    s = (r + k * a) % _ED_L
    return r_enc + s.to_bytes(32, "little")


def _register_live_node(base_url: str, token: str, display_name: str) -> str:
    seed, pub = _ed25519_keygen()
    device_net_id = "dn_" + hashlib.sha256(pub).hexdigest()[:32]
    pub_b64 = base64.b64encode(pub).decode("ascii")
    headers = {"Authorization": f"Bearer {token}"}

    ch = httpx.post(
        f"{base_url}/v1/mesh/devicenet/challenge",
        json={"device_net_id": device_net_id, "public_key": pub_b64},
        headers=headers,
        timeout=10.0,
    )
    ch.raise_for_status()
    nonce_b64 = ch.json()["nonce"]
    nonce_raw = base64.b64decode(nonce_b64)
    sig_b64 = base64.b64encode(_ed25519_sign(seed, pub, nonce_raw)).decode("ascii")

    reg = httpx.post(
        f"{base_url}/v1/mesh/devicenet/register",
        json={
            "terminal_id": f"term-{secrets.token_hex(4)}",
            "device_net_id": device_net_id,
            "public_key": pub_b64,
            "nonce": nonce_b64,
            "signature": sig_b64,
            "boot_id": f"boot-{secrets.token_hex(4)}",
            "display_name": display_name,
            "capabilities": ["terminal", "files"],
            "endpoints": ["/ip4/127.0.0.1/udp/4001/quic-v1"],
        },
        headers=headers,
        timeout=10.0,
    )
    reg.raise_for_status()
    return reg.json()["node_id"]


def _free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def _spawn_control_server(binary_path: str) -> tuple[subprocess.Popen[bytes], str]:
    port = _free_port()
    base_url = f"http://127.0.0.1:{port}"
    env = os.environ.copy()
    env.update(
        {
            "HARNESS_CONTROL_LISTEN_ADDR": f"127.0.0.1:{port}",
            "HARNESS_CONTROL_PUBLIC_BASE_URL": base_url,
            "HARNESS_CONTROL_DB_DRIVER": "sqlite",
            "HARNESS_CONTROL_DB_DSN": ":memory:",
            "HARNESS_CONTROL_JWT_SECRET": "sdk-e2e-test-jwt-secret-32-bytes!!",
        }
    )
    proc = subprocess.Popen(
        [binary_path],
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
    )
    deadline = time.monotonic() + 15.0
    while time.monotonic() < deadline:
        if proc.poll() is not None:
            stderr = proc.stderr.read().decode("utf-8", errors="replace") if proc.stderr else ""
            raise RuntimeError(f"harness-control exited prematurely: {stderr}")
        try:
            resp = httpx.get(f"{base_url}/healthz", timeout=1.0)
            if resp.status_code == 200:
                return proc, base_url
        except httpx.HTTPError:
            pass
        time.sleep(0.1)
    proc.terminate()
    raise TimeoutError("Timed out waiting for harness-control /healthz")


@pytest.fixture(scope="module")
def live_control_url() -> Generator[str, None, None]:
    external_url = os.environ.get("HARNESS_CONTROL_URL", "").strip()
    if external_url:
        yield external_url.rstrip("/")
        return

    binary_path = os.environ.get("HARNESS_CONTROL_BIN", "").strip()
    if not binary_path or not os.path.isfile(binary_path):
        pytest.skip("HARNESS_CONTROL_BIN or HARNESS_CONTROL_URL not configured")

    proc, url = _spawn_control_server(binary_path)
    try:
        yield url
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=5)


def test_live_sync_full_lifecycle_and_i18n(live_control_url: str) -> None:
    with HarnessClient(live_control_url, accept_language="en-US") as client:
        assert client.healthz().status == "ok"
        assert client.readyz().status == "ready"

        # 1. Auth setup + duplicate setup localization (en-US vs zh-CN)
        assert client.auth.setup_status().initialized is False
        setup = client.auth.setup("admin", "AdminPass123!", display_name="Seattle Admin")
        assert setup.user.platform_role == "admin"
        assert client.auth.setup_status().initialized is True

        with pytest.raises(ConflictError) as en_conflict:
            client.auth.setup("admin2", "AdminPass123!", accept_language="en-US")
        with pytest.raises(ConflictError) as zh_conflict:
            client.auth.setup("admin2", "AdminPass123!", accept_language="zh-CN")

        assert en_conflict.value.code == "already_initialized"
        assert zh_conflict.value.code == "already_initialized"
        assert en_conflict.value.message.isascii()
        assert zh_conflict.value.message != en_conflict.value.message
        assert any(ord(ch) > 127 for ch in zh_conflict.value.message)

        # Unauthenticated error mapping
        with pytest.raises(AuthenticationError) as unauth_err:
            client.auth.me()
        assert unauth_err.value.status_code == 401

        # Login + me + change_password
        login = client.auth.login("admin", "AdminPass123!")
        client.set_token(login.token)
        me = client.auth.me()
        assert me.id == setup.user.id
        assert client.auth.change_password("AdminPass123!", "AdminPass456!").ok is True
        relogin = client.auth.login("admin", "AdminPass456!")
        client.set_token(relogin.token)

        # 2. Users CRUD + external shadow sync
        member = client.users.create(
            "alice",
            "MemberPass123!",
            display_name="Alice Dev",
            platform_role="member",
        )
        assert member.platform_role == "member"
        users = client.users.list(auth_provider="local", q="alice")
        assert any(u.id == member.id for u in users)
        fetched = client.users.get(member.id)
        assert fetched.username == "alice"
        updated_member = client.users.update(member.id, display_name="Alice Updated")
        assert updated_member.display_name == "Alice Updated"
        assert client.users.reset_password(member.id, "MemberPass456!").ok is True
        ext_user = client.users.upsert_external(
            "oidc",
            "oidc-subject-42",
            username="bob",
            display_name="Bob Shadow",
            platform_role="member",
        )
        assert ext_user.auth_provider == "oidc"

        # Non-admin permission denied (403)
        with HarnessClient(live_control_url) as member_client:
            m_login = member_client.auth.login("alice", "MemberPass456!")
            member_client.set_token(m_login.token)
            with pytest.raises(PermissionDeniedError) as perm_err:
                member_client.users.list()
            assert perm_err.value.status_code == 403

        # 3. Nodes & Pairing + real Ed25519 node registration
        pair_code = client.nodes.start_pairing(ttl_seconds=120)
        assert "-" in pair_code.code
        exchanged = client.nodes.exchange_pairing(pair_code.code, node_id="workstation-1")
        assert exchanged.token and exchanged.user_id == me.id

        node_id = _register_live_node(live_control_url, exchanged.token, "Primary Dev Node")
        listed_nodes = client.nodes.list(status="active", ids=[node_id], owner_id=me.id)
        assert len(listed_nodes) == 1 and listed_nodes[0].id == node_id
        node_detail = client.nodes.get(node_id)
        assert node_detail.display_name == "Primary Dev Node"
        node_updated = client.nodes.update(
            node_id,
            display_name="Primary Dev Node v2",
            capabilities=["terminal", "files", "git"],
        )
        assert node_updated.display_name == "Primary Dev Node v2"
        assert "git" in node_updated.capabilities

        # 404 mapping
        with pytest.raises(NotFoundError):
            client.nodes.get("01950000-0000-7000-8000-000000000099")

        # 4. Relays CRUD
        relay = client.relays.create(
            "us-west-turn",
            "turn",
            "turn:turn.example.com:3478",
            region="us-west-2",
            auth_config=RelayAuthConfig(shared_secret="live-secret"),
            weight=120,
            enabled=True,
        )
        assert relay.has_auth_config is True
        assert any(r.id == relay.id for r in client.relays.list(kind="turn", enabled=True))
        relay_patched = client.relays.update(relay.id, weight=80, enabled=False)
        assert relay_patched.weight == 80 and relay_patched.enabled is False
        assert client.relays.delete(relay.id).ok is True

        # 5. Connections audit report & query
        conn = client.connections.report(
            src_node_id=node_id,
            dst_node_id=node_id,
            path_kind="p2p",
            status="active",
            capability="dsh",
            rtt_ms=11,
        )
        assert conn.rtt_ms == 11
        conn_page = client.connections.list(node_id=node_id, path_kind="p2p", limit=10)
        assert conn_page.total >= 1
        assert any(c.id == conn.id for c in conn_page.connections)

        # 6. Instances & Hosts
        host = client.instances.register_host(
            "e2e-host-1",
            "http://127.0.0.1:19999",
            capacity=HostCapacity(slots_total=4, slots_used=0, slots_warm=1),
        )
        assert host.host_id == "e2e-host-1"
        hb = client.instances.heartbeat_host(
            "e2e-host-1",
            capacity=HostCapacity(slots_total=4, slots_used=1, slots_warm=1),
            memory_used_mib=512,
            memory_cap_mib=4096,
        )
        assert hb.memory_used_mib == 512
        assert any(h.host_id == "e2e-host-1" for h in client.instances.list_hosts())

        inst = client.instances.create(
            provider="sandbox_slot",
            desired_state="running",
            spec=InstanceSpec(
                limits=InstanceLimits(cpu_milli=1000, memory_mib=1024, pids=128),
                idle_suspend_seconds=600,
            ),
            start_now=False,
        )
        assert inst.phase == "suspended"
        assert client.instances.get(inst.id).id == inst.id
        assert any(i.id == inst.id for i in client.instances.list(phase="suspended"))
        assert client.instances.suspend(inst.id).phase == "suspended"
        assert client.instances.stop(inst.id).phase == "stopped"
        assert client.instances.proxy_url(inst.id, "status").endswith(
            f"/v1/instances/{inst.id}/proxy/status"
        )
        assert client.instances.delete(inst.id).ok is True

        # 7. Policies (create, list, PATCH update, capabilities en-US vs zh-CN, register, ticket, delete)
        en_caps = client.policies.list_capabilities(accept_language="en-US")
        zh_caps = client.policies.list_capabilities(accept_language="zh-CN")
        en_mesh = next(d for d in en_caps if d.domain == "mesh")
        zh_mesh = next(d for d in zh_caps if d.domain == "mesh")
        en_connect = next(c for c in en_mesh.capabilities if c.action == "connect")
        zh_connect = next(c for c in zh_mesh.capabilities if c.action == "connect")
        assert en_connect.label == "Connect Peer"
        assert zh_connect.label != en_connect.label
        assert any(ord(ch) > 127 for ch in zh_connect.label)

        custom_dom = client.policies.register_capability(
            "ci_pipeline",
            [PolicyCapability(action="build:trigger", label="Trigger Build", description="Trigger CI")],
            description="CI automation domain",
        )
        assert custom_dom.domain == "ci_pipeline"

        rule = client.policies.create(
            domain="dsh",
            subject_type="user",
            subject_id=member.id,
            resource_type="node",
            resource_id=node_id,
            action="route:sidebar/files/read",
            effect="allow",
            conditions={"readonly": True, "paths": ["/workspace"]},
        )
        assert rule.effect == "allow"
        assert any(r.id == rule.id for r in client.policies.list(domain="dsh", resource_id=node_id))

        patched_rule = client.policies.update(
            rule.id,
            effect="deny",
            conditions=None,
            extra={"reason": "maintenance window"},
        )
        assert patched_rule.effect == "deny"
        assert patched_rule.conditions == {}
        assert patched_rule.extra.get("reason") == "maintenance window"

        ticket = client.policies.issue_ticket(node_id, domain="dsh", ttl_seconds=180)
        assert ticket.ticket.count(".") == 2
        assert ticket.public_key
        assert ticket.claims.node_id == node_id
        assert ticket.claims.is_owner is True
        assert ticket.claims.domain_claims.get("pep") == "dsh-gatekeeper"

        assert client.policies.delete(rule.id).ok is True

        # Archive node at the end (soft-retire, never hard-deleted)
        archived = client.nodes.archive(node_id)
        assert archived.status == "archived"


async def test_live_async_client_e2e(live_control_url: str) -> None:
    async with AsyncHarnessClient(live_control_url, accept_language="en-US") as client:
        assert (await client.healthz()).status == "ok"
        login = await client.auth.login("admin", "AdminPass456!")
        client.set_token(login.token)

        me = await client.auth.me()
        assert me.platform_role == "admin"

        users = await client.users.list()
        assert len(users) >= 2

        hosts = await client.instances.list_hosts()
        assert len(hosts) >= 1

        en_caps = await client.policies.list_capabilities(accept_language="en-US")
        zh_caps = await client.policies.list_capabilities(accept_language="zh-CN")
        en_mesh = next(d for d in en_caps if d.domain == "mesh")
        zh_mesh = next(d for d in zh_caps if d.domain == "mesh")
        assert en_mesh.description.isascii()
        assert zh_mesh.description != en_mesh.description
        assert any(ord(ch) > 127 for ch in zh_mesh.description)

        # Create, patch, and delete a policy asynchronously
        pol = await client.policies.create(
            domain="mesh",
            subject_type="any",
            subject_id="*",
            resource_type="node",
            resource_id="*",
            action="signal",
            effect="allow",
        )
        updated = await client.policies.update(pol.id, effect="deny")
        assert updated.effect == "deny"
        assert (await client.policies.delete(pol.id)).ok is True
