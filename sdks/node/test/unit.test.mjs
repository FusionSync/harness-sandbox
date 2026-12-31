import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import test from 'node:test';

import {
  HarnessAPIError,
  HarnessControlClient,
  isHarnessAPIError,
} from '../dist/index.js';

const NOW_ISO = '2026-01-15T12:00:00Z';
const USER_ID = '01950000-0000-7000-8000-000000000001';
const NODE_ID = '01950000-0000-7000-8000-000000000002';
const RELAY_ID = '01950000-0000-7000-8000-000000000003';
const INSTANCE_ID = '01950000-0000-7000-8000-000000000004';
const POLICY_ID = '01950000-0000-7000-8000-000000000005';
const CONN_ID = '01950000-0000-7000-8000-000000000006';

function jsonResponse(body, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

function sampleUser(username = 'admin', platformRole = 'admin') {
  return {
    id: USER_ID,
    authProvider: 'local',
    authSubject: username,
    username,
    platformRole,
    displayName: 'Platform Admin',
    status: 'active',
    extra: {},
    createdAt: NOW_ISO,
    updatedAt: NOW_ISO,
  };
}

function sampleNode(status = 'active') {
  return {
    id: NODE_ID,
    deviceNetId: 'dn_0123456789abcdef0123456789abcdef',
    publicKey: 'AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=',
    ownerId: USER_ID,
    displayName: 'Seattle Dev Box',
    capabilities: ['terminal', 'files'],
    status,
    presence: 'online',
    bootId: 'boot-1',
    endpoints: ['/ip4/10.0.0.2/udp/4001/quic-v1'],
    lastSeenAt: NOW_ISO,
    extra: {},
    createdAt: NOW_ISO,
    updatedAt: NOW_ISO,
  };
}

function sampleRelay() {
  return {
    id: RELAY_ID,
    name: 'us-west-turn',
    kind: 'turn',
    endpoint: 'turn:turn.example.com:3478',
    region: 'us-west-2',
    hasAuthConfig: true,
    weight: 100,
    enabled: true,
    extra: {},
    createdAt: NOW_ISO,
    updatedAt: NOW_ISO,
  };
}

function sampleConnection() {
  return {
    id: CONN_ID,
    startedAt: NOW_ISO,
    connectionId: 'conn-001',
    srcNodeId: NODE_ID,
    srcOwnerId: USER_ID,
    dstNodeId: NODE_ID,
    dstOwnerId: USER_ID,
    capability: 'dsh',
    pathKind: 'p2p',
    relayEndpoint: '',
    rttMs: 12,
    status: 'active',
    closeReason: '',
  };
}

function sampleInstance(phase = 'suspended') {
  return {
    id: INSTANCE_ID,
    ownerId: USER_ID,
    nodeId: NODE_ID,
    provider: 'sandbox_slot',
    providerRef: 'host-1:slot-0',
    desiredState: 'running',
    phase,
    leaseEpoch: 2,
    spec: {
      limits: { cpu_milli: 2000, memory_mib: 2048, pids: 256 },
      mounts: [],
      idle_suspend_seconds: 1800,
    },
    tunnelBase: `http://control.example.com/v1/instances/${INSTANCE_ID}/proxy`,
    extra: {},
    createdAt: NOW_ISO,
    updatedAt: NOW_ISO,
  };
}

function samplePolicy(effect = 'allow') {
  return {
    id: POLICY_ID,
    source: 'admin',
    domain: 'dsh',
    subjectType: 'user',
    subjectId: USER_ID,
    resourceType: 'node',
    resourceId: NODE_ID,
    action: 'route:sidebar/files/read',
    effect,
    conditions: { readonly: true },
    extra: {},
    createdAt: NOW_ISO,
    updatedAt: NOW_ISO,
  };
}

test('dual ESM and CJS exports load cleanly', () => {
  const require = createRequire(import.meta.url);
  const cjs = require('../dist/index.cjs');
  assert.equal(typeof cjs.HarnessControlClient, 'function');
  assert.equal(typeof cjs.HarnessAPIError, 'function');
  assert.equal(typeof cjs.isHarnessAPIError, 'function');
});

test('covers all 7 API domains, query serialization, Accept-Language, and dynamic getToken', async () => {
  const requests = [];
  let dynamicToken = 'tok-initial';

  const mockFetch = async (input, init = {}) => {
    const url = new URL(String(input));
    const method = (init.method || 'GET').toUpperCase();
    const headers = init.headers || {};
    const body = typeof init.body === 'string' ? JSON.parse(init.body) : undefined;
    requests.push({ method, url, headers, body });

    const p = url.pathname;
    if (method === 'GET' && p === '/healthz') return jsonResponse({ status: 'ok' });
    if (method === 'GET' && p === '/readyz') return jsonResponse({ status: 'ready' });
    if (method === 'GET' && p === '/v1/auth/setup-status') return jsonResponse({ initialized: false });
    if (method === 'POST' && p === '/v1/auth/setup') {
      return jsonResponse({ token: 'tok-setup', expiresAt: NOW_ISO, user: sampleUser() }, 201);
    }
    if (method === 'POST' && p === '/v1/auth/login') {
      return jsonResponse({ token: 'tok-login', expiresAt: NOW_ISO, user: sampleUser() });
    }
    if (method === 'GET' && p === '/v1/auth/me') return jsonResponse(sampleUser());
    if (method === 'PUT' && p === '/v1/auth/password') return jsonResponse({ ok: true });

    if (method === 'GET' && p === '/v1/users') return jsonResponse({ users: [sampleUser()] });
    if (method === 'POST' && p === '/v1/users') return jsonResponse(sampleUser('alice', 'member'), 201);
    if (method === 'GET' && p === `/v1/users/${USER_ID}`) return jsonResponse(sampleUser());
    if (method === 'PATCH' && p === `/v1/users/${USER_ID}`) return jsonResponse(sampleUser());
    if (method === 'POST' && p === `/v1/users/${USER_ID}/reset-password`) return jsonResponse({ ok: true });
    if (method === 'PUT' && p === '/v1/users/external') return jsonResponse(sampleUser('oidc-user', 'member'));

    if (method === 'GET' && p === '/v1/nodes') return jsonResponse({ nodes: [sampleNode()] });
    if (method === 'GET' && p === `/v1/nodes/${NODE_ID}`) return jsonResponse(sampleNode());
    if (method === 'PATCH' && p === `/v1/nodes/${NODE_ID}`) return jsonResponse(sampleNode());
    if (method === 'POST' && p === `/v1/nodes/${NODE_ID}/archive`) return jsonResponse(sampleNode('archived'));
    if (method === 'POST' && p === '/v1/pair/start') return jsonResponse({ code: 'WXYZ-2345', expiresAt: NOW_ISO });
    if (method === 'POST' && p === '/v1/pair/exchange') {
      return jsonResponse({
        token: 'node-jwt',
        tenantId: 'default',
        userId: USER_ID,
        subject: 'node-1',
        expiresAt: NOW_ISO,
      });
    }

    if (method === 'GET' && p === '/v1/relays') return jsonResponse({ relays: [sampleRelay()] });
    if (method === 'POST' && p === '/v1/relays') return jsonResponse(sampleRelay(), 201);
    if (method === 'PATCH' && p === `/v1/relays/${RELAY_ID}`) return jsonResponse(sampleRelay());
    if (method === 'DELETE' && p === `/v1/relays/${RELAY_ID}`) return jsonResponse({ ok: true });

    if (method === 'GET' && p === '/v1/connections') {
      return jsonResponse({ connections: [sampleConnection()], total: 1 });
    }
    if (method === 'POST' && p === '/v1/connections/report') return jsonResponse(sampleConnection(), 201);

    if (method === 'GET' && p === '/v1/instances') return jsonResponse({ instances: [sampleInstance()] });
    if (method === 'POST' && p === '/v1/instances') return jsonResponse(sampleInstance(), 201);
    if (method === 'GET' && p === `/v1/instances/${INSTANCE_ID}`) return jsonResponse(sampleInstance());
    if (method === 'POST' && p === `/v1/instances/${INSTANCE_ID}/start`) return jsonResponse(sampleInstance('running'));
    if (method === 'POST' && p === `/v1/instances/${INSTANCE_ID}/suspend`) return jsonResponse(sampleInstance('suspended'));
    if (method === 'POST' && p === `/v1/instances/${INSTANCE_ID}/stop`) return jsonResponse(sampleInstance('stopped'));
    if (method === 'DELETE' && p === `/v1/instances/${INSTANCE_ID}`) return jsonResponse({ ok: true });
    if (method === 'GET' && p === '/v1/hosts') {
      return jsonResponse({
        hosts: [
          {
            hostId: 'host-1',
            baseUrl: 'http://127.0.0.1:9000',
            provider: 'sandbox_slot',
            draining: false,
            capacity: { slotsTotal: 8, slotsUsed: 1, slotsWarm: 1, activeTurns: 0, draining: false },
            lastHeartbeat: NOW_ISO,
          },
        ],
      });
    }
    if (method === 'POST' && (p === '/v1/hosts/register' || p === '/v1/hosts/heartbeat')) {
      return jsonResponse({
        hostId: 'host-1',
        baseUrl: 'http://127.0.0.1:9000',
        provider: 'sandbox_slot',
        draining: false,
        capacity: { slotsTotal: 8, slotsUsed: 1, slotsWarm: 1, activeTurns: 0, draining: false },
        lastHeartbeat: NOW_ISO,
      });
    }

    if (method === 'GET' && p === '/v1/policies') return jsonResponse({ policies: [samplePolicy()] });
    if (method === 'POST' && p === '/v1/policies') return jsonResponse(samplePolicy());
    if (method === 'PATCH' && p === `/v1/policies/${POLICY_ID}`) return jsonResponse(samplePolicy('deny'));
    if (method === 'DELETE' && p === `/v1/policies/${POLICY_ID}`) return jsonResponse({ ok: true });
    if (method === 'GET' && p === '/v1/policy/capabilities') {
      return jsonResponse({
        domains: [{ domain: 'mesh', description: 'Mesh', capabilities: [{ action: 'connect', label: 'Connect Peer' }] }],
      });
    }
    if (method === 'POST' && p === '/v1/policy/capabilities') {
      return jsonResponse({
        domain: 'ci',
        description: 'CI',
        capabilities: [{ action: 'job:run', label: 'Run Job' }],
      });
    }
    if (method === 'POST' && p === '/v1/policy/ticket') {
      return jsonResponse({
        ticket: 'eyJ.ticket.sig',
        publicKey: 'cHVia2V5',
        claims: { domain: 'dsh', node_id: NODE_ID, owner_id: USER_ID, is_owner: true, allow: ['*'] },
      });
    }

    return jsonResponse({ code: 'not_found', message: `unexpected ${method} ${p}` }, 404);
  };

  const client = new HarnessControlClient({
    baseUrl: 'http://control.example.com/',
    getToken: async () => dynamicToken,
    acceptLanguage: 'en-US',
    fetch: mockFetch,
  });

  assert.equal((await client.healthz()).status, 'ok');
  assert.equal((await client.readyz()).status, 'ready');
  assert.equal((await client.auth.setupStatus()).initialized, false);
  assert.equal((await client.auth.setup({ username: 'admin', password: 'Secret123!' })).token, 'tok-setup');
  const login = await client.auth.login({ username: 'admin', password: 'Secret123!' });
  dynamicToken = login.token;

  assert.equal((await client.auth.me({ acceptLanguage: 'zh-CN' })).id, USER_ID);
  assert.equal((await client.auth.changePassword({ oldPassword: 'a', newPassword: 'b' })).ok, true);

  const meReq = requests.find((r) => r.url.pathname === '/v1/auth/me');
  assert.equal(meReq.headers.Authorization, 'Bearer tok-login');
  assert.equal(meReq.headers['Accept-Language'], 'zh-CN');

  // Users
  assert.equal((await client.users.list({ status: 'active', authProvider: 'local', q: 'adm' })).length, 1);
  assert.equal((await client.users.create({ username: 'alice', password: 'Secret123!' })).username, 'alice');
  assert.equal((await client.users.get(USER_ID)).id, USER_ID);
  assert.equal((await client.users.update(USER_ID, { displayName: 'Renamed' })).id, USER_ID);
  assert.equal((await client.users.resetPassword(USER_ID, 'NewPass123!')).ok, true);
  assert.equal((await client.users.upsertExternal({ authProvider: 'oidc', authSubject: 'sub-1' })).username, 'oidc-user');

  // Nodes & Pairing
  const nodes = await client.nodes.list({ status: 'active', ids: [NODE_ID], ownerId: USER_ID });
  assert.equal(nodes.length, 1);
  const nodesReq = requests.find((r) => r.url.pathname === '/v1/nodes');
  assert.equal(nodesReq.url.searchParams.get('ids'), NODE_ID);
  assert.equal(nodesReq.url.searchParams.get('owner_id'), USER_ID);
  assert.equal((await client.nodes.get(NODE_ID)).id, NODE_ID);
  assert.equal((await client.nodes.update(NODE_ID, { displayName: 'Box 2' })).id, NODE_ID);
  assert.equal((await client.nodes.archive(NODE_ID)).status, 'archived');
  assert.equal((await client.nodes.startPairing({ ttlSeconds: 60 })).code, 'WXYZ-2345');
  assert.equal((await client.nodes.exchangePairing({ code: 'WXYZ-2345', nodeId: 'node-1' })).token, 'node-jwt');
  const pairExchangeReq = requests.find((r) => r.url.pathname === '/v1/pair/exchange');
  assert.equal(pairExchangeReq.headers.Authorization, undefined);

  // Relays
  assert.equal((await client.relays.list({ kind: 'turn', enabled: true })).length, 1);
  assert.equal((await client.relays.create({ name: 'r', kind: 'turn', endpoint: 'turn:turn.example.com:3478' })).id, RELAY_ID);
  assert.equal((await client.relays.update(RELAY_ID, { enabled: false })).id, RELAY_ID);
  assert.equal((await client.relays.delete(RELAY_ID)).ok, true);

  // Connections
  const connRes = await client.connections.list({
    status: 'active',
    pathKind: 'p2p',
    nodeId: NODE_ID,
    from: new Date('2026-01-01T00:00:00Z'),
    limit: 10,
  });
  assert.equal(connRes.total, 1);
  assert.equal(
    (
      await client.connections.report({
        srcNodeId: NODE_ID,
        dstNodeId: NODE_ID,
        pathKind: 'p2p',
        status: 'active',
        rttMs: 12,
      })
    ).rttMs,
    12,
  );

  // Instances & Hosts
  assert.equal((await client.instances.list({ phase: 'suspended', provider: 'sandbox_slot' })).length, 1);
  assert.equal((await client.instances.create({ provider: 'sandbox_slot', startNow: false })).id, INSTANCE_ID);
  assert.equal((await client.instances.get(INSTANCE_ID)).id, INSTANCE_ID);
  assert.equal((await client.instances.start(INSTANCE_ID)).phase, 'running');
  assert.equal((await client.instances.suspend(INSTANCE_ID)).phase, 'suspended');
  assert.equal((await client.instances.stop(INSTANCE_ID)).phase, 'stopped');
  assert.equal((await client.instances.delete(INSTANCE_ID)).ok, true);
  assert.equal(
    client.instances.proxyUrl(INSTANCE_ID, '/api/ping'),
    `http://control.example.com/v1/instances/${INSTANCE_ID}/proxy/api/ping`,
  );
  assert.equal(
    client.instances.proxyUrl(INSTANCE_ID),
    `http://control.example.com/v1/instances/${INSTANCE_ID}/proxy/`,
  );
  assert.equal((await client.instances.listHosts()).length, 1);
  assert.equal(
    (await client.instances.registerHost({ hostId: 'host-1', baseUrl: 'http://127.0.0.1:9000' })).hostId,
    'host-1',
  );
  assert.equal(
    (await client.instances.heartbeatHost({ hostId: 'host-1', memoryUsedMib: 512 })).hostId,
    'host-1',
  );

  // Policies (including PATCH explicit null clearing vs omitted keys)
  assert.equal((await client.policies.list({ domain: 'dsh', source: 'admin' })).length, 1);
  assert.equal(
    (
      await client.policies.create({
        domain: 'dsh',
        subjectType: 'user',
        subjectId: USER_ID,
        resourceType: 'node',
        resourceId: NODE_ID,
        action: 'route:sidebar/files/read',
        effect: 'allow',
      })
    ).id,
    POLICY_ID,
  );
  const patched = await client.policies.update(POLICY_ID, {
    effect: 'deny',
    conditions: null,
    expiresAt: null,
  });
  assert.equal(patched.effect, 'deny');
  const patchReq = requests.find(
    (r) => r.method === 'PATCH' && r.url.pathname === `/v1/policies/${POLICY_ID}`,
  );
  assert.deepEqual(patchReq.body, { effect: 'deny', conditions: null, expiresAt: null });

  assert.equal((await client.policies.delete(POLICY_ID)).ok, true);
  assert.equal((await client.policies.listCapabilities()).length, 1);
  assert.equal(
    (
      await client.policies.registerCapability({
        domain: 'ci',
        description: 'CI',
        capabilities: [{ action: 'job:run', label: 'Run Job' }],
      })
    ).domain,
    'ci',
  );
  assert.equal((await client.policies.issueTicket({ nodeId: NODE_ID, domain: 'dsh' })).ticket, 'eyJ.ticket.sig');
});

test('maps non-2xx JSON and plain-text errors to HarnessAPIError', async () => {
  const client = new HarnessControlClient({
    baseUrl: 'http://control.example.com',
    fetch: async (input) => {
      const url = new URL(String(input));
      if (url.pathname === '/v1/auth/me') {
        return jsonResponse({ code: 'unauthenticated', message: 'missing bearer token' }, 401);
      }
      return new Response('upstream unavailable', { status: 503 });
    },
  });

  await assert.rejects(
    () => client.auth.me(),
    (err) => {
      assert.equal(isHarnessAPIError(err), true);
      assert.equal(err instanceof HarnessAPIError, true);
      assert.equal(err.status, 401);
      assert.equal(err.code, 'unauthenticated');
      assert.equal(err.message, 'missing bearer token');
      assert.deepEqual(err.details, { code: 'unauthenticated', message: 'missing bearer token' });
      return true;
    },
  );

  await assert.rejects(
    () => client.readyz(),
    (err) => {
      assert.equal(isHarnessAPIError(err), true);
      assert.equal(err.status, 503);
      assert.equal(err.code, 'http_503');
      assert.equal(err.message, 'upstream unavailable');
      return true;
    },
  );
});
