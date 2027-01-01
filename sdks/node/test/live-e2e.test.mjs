import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { createHash, generateKeyPairSync, randomBytes, sign } from 'node:crypto';
import { existsSync } from 'node:fs';
import net from 'node:net';
import test from 'node:test';

import { HarnessControlClient, isHarnessAPIError } from '../dist/index.js';

function findFreePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.on('error', reject);
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address();
      srv.close(() => resolve(addr.port));
    });
  });
}

async function waitForHealthz(baseUrl, timeoutMs = 15_000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(`${baseUrl}/healthz`);
      if (res.ok) return;
    } catch {
      // retry until ready
    }
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error(`Timed out waiting for ${baseUrl}/healthz`);
}

async function startLiveControlServer(binaryPath) {
  const port = await findFreePort();
  const baseUrl = `http://127.0.0.1:${port}`;
  const proc = spawn(binaryPath, [], {
    env: {
      ...process.env,
      HARNESS_CONTROL_LISTEN_ADDR: `127.0.0.1:${port}`,
      HARNESS_CONTROL_PUBLIC_BASE_URL: baseUrl,
      HARNESS_CONTROL_DB_DRIVER: 'sqlite',
      HARNESS_CONTROL_DB_DSN: ':memory:',
      HARNESS_CONTROL_JWT_SECRET: 'node-sdk-e2e-jwt-secret-32-bytes!!',
    },
    stdio: ['ignore', 'pipe', 'pipe'],
  });

  let stderrBuf = '';
  proc.stderr.on('data', (chunk) => {
    stderrBuf += chunk.toString();
  });

  try {
    await waitForHealthz(baseUrl);
  } catch (err) {
    proc.kill('SIGTERM');
    throw new Error(`${err.message}\nstderr:\n${stderrBuf}`);
  }

  return {
    baseUrl,
    stop: async () => {
      if (proc.exitCode === null) {
        proc.kill('SIGTERM');
        await new Promise((resolve) => {
          const timer = setTimeout(() => {
            proc.kill('SIGKILL');
            resolve();
          }, 5000);
          proc.once('exit', () => {
            clearTimeout(timer);
            resolve();
          });
        });
      }
    },
  };
}

async function registerLiveNode(baseUrl, token, displayName) {
  const { publicKey, privateKey } = generateKeyPairSync('ed25519');
  const spkiDer = publicKey.export({ type: 'spki', format: 'der' });
  // Raw 32-byte Ed25519 public key sits at the end of the 44-byte SPKI DER envelope.
  const rawPub = spkiDer.subarray(spkiDer.length - 32);
  const deviceNetId = `dn_${createHash('sha256').update(rawPub).digest('hex').slice(0, 32)}`;
  const pubB64 = rawPub.toString('base64');

  const chRes = await fetch(`${baseUrl}/v1/mesh/devicenet/challenge`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify({ device_net_id: deviceNetId, public_key: pubB64 }),
  });
  assert.equal(chRes.status, 200);
  const { nonce } = await chRes.json();
  const signature = sign(null, Buffer.from(nonce, 'base64'), privateKey).toString('base64');

  const regRes = await fetch(`${baseUrl}/v1/mesh/devicenet/register`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify({
      terminal_id: `term-${randomBytes(4).toString('hex')}`,
      device_net_id: deviceNetId,
      public_key: pubB64,
      nonce,
      signature,
      boot_id: `boot-${randomBytes(4).toString('hex')}`,
      display_name: displayName,
      capabilities: ['terminal', 'files'],
      endpoints: ['/ip4/127.0.0.1/udp/4001/quic-v1'],
    }),
  });
  assert.equal(regRes.status, 200);
  const regBody = await regRes.json();
  return regBody.node_id;
}

const externalUrl = (process.env.HARNESS_CONTROL_URL || '').trim().replace(/\/+$/, '');
const binaryPath = (process.env.HARNESS_CONTROL_BIN || '').trim();
const hasLiveTarget = Boolean(externalUrl || (binaryPath && existsSync(binaryPath)));

test(
  'live E2E against real harness-control covers all 7 domains and en-US/zh-CN i18n',
  { skip: !hasLiveTarget ? 'HARNESS_CONTROL_BIN or HARNESS_CONTROL_URL not configured' : false },
  async () => {
    const server = externalUrl ? null : await startLiveControlServer(binaryPath);
    const baseUrl = externalUrl || server.baseUrl;

    try {
      const client = new HarnessControlClient({
        baseUrl,
        acceptLanguage: 'en-US',
      });

      assert.equal((await client.healthz()).status, 'ok');
      assert.equal((await client.readyz()).status, 'ready');

      // 1. Auth setup + en-US vs zh-CN duplicate setup localization
      assert.equal((await client.auth.setupStatus()).initialized, false);
      const setup = await client.auth.setup({
        username: 'admin',
        password: 'AdminPass123!',
        displayName: 'Seattle Admin',
      });
      assert.equal(setup.user.platformRole, 'admin');
      assert.equal((await client.auth.setupStatus()).initialized, true);

      let enErr;
      try {
        await client.auth.setup(
          { username: 'dup', password: 'AdminPass123!' },
          { acceptLanguage: 'en-US' },
        );
      } catch (err) {
        enErr = err;
      }
      let zhErr;
      try {
        await client.auth.setup(
          { username: 'dup', password: 'AdminPass123!' },
          { acceptLanguage: 'zh-CN' },
        );
      } catch (err) {
        zhErr = err;
      }

      assert.equal(isHarnessAPIError(enErr), true);
      assert.equal(isHarnessAPIError(zhErr), true);
      assert.equal(enErr.status, 409);
      assert.equal(enErr.code, 'already_initialized');
      assert.equal(zhErr.status, 409);
      assert.equal(zhErr.code, 'already_initialized');
      assert.notEqual(zhErr.message, enErr.message);
      assert.equal(/[^\x00-\x7f]/.test(zhErr.message), true);

      // Login + me + changePassword
      const login = await client.auth.login({ username: 'admin', password: 'AdminPass123!' });
      client.setToken(login.token);
      const me = await client.auth.me();
      assert.equal(me.id, setup.user.id);
      assert.equal(
        (await client.auth.changePassword({ oldPassword: 'AdminPass123!', newPassword: 'AdminPass456!' })).ok,
        true,
      );
      const relogin = await client.auth.login({ username: 'admin', password: 'AdminPass456!' });
      client.setToken(relogin.token);

      // 2. Users CRUD + external shadow sync
      const member = await client.users.create({
        username: 'alice',
        password: 'MemberPass123!',
        displayName: 'Alice Dev',
        platformRole: 'member',
      });
      assert.equal(member.platformRole, 'member');
      const userList = await client.users.list({ authProvider: 'local', q: 'alice' });
      assert.equal(userList.some((u) => u.id === member.id), true);
      assert.equal((await client.users.get(member.id)).username, 'alice');
      assert.equal((await client.users.update(member.id, { displayName: 'Alice Updated' })).displayName, 'Alice Updated');
      assert.equal((await client.users.resetPassword(member.id, 'MemberPass456!')).ok, true);
      const extUser = await client.users.upsertExternal({
        authProvider: 'oidc',
        authSubject: 'oidc-node-99',
        username: 'bob',
        displayName: 'Bob External',
      });
      assert.equal(extUser.authProvider, 'oidc');

      // 3. Nodes & Pairing + real Ed25519 node registration
      const pair = await client.nodes.startPairing({ ttlSeconds: 120 });
      assert.equal(pair.code.includes('-'), true);
      const exchanged = await client.nodes.exchangePairing({ code: pair.code, nodeId: 'node-ts-1' });
      assert.equal(exchanged.userId, me.id);

      const nodeId = await registerLiveNode(baseUrl, exchanged.token, 'TypeScript Live Node');
      const listedNodes = await client.nodes.list({ status: 'active', ids: [nodeId], ownerId: me.id });
      assert.equal(listedNodes.length, 1);
      assert.equal((await client.nodes.get(nodeId)).displayName, 'TypeScript Live Node');
      const updatedNode = await client.nodes.update(nodeId, {
        displayName: 'TypeScript Live Node v2',
        capabilities: ['terminal', 'files', 'git'],
      });
      assert.equal(updatedNode.displayName, 'TypeScript Live Node v2');

      // 4. Relays CRUD
      const relay = await client.relays.create({
        name: 'ts-turn',
        kind: 'turn',
        endpoint: 'turn:turn.example.com:3478',
        region: 'us-west-2',
        authConfig: { sharedSecret: 'live-secret' },
        weight: 90,
        enabled: true,
      });
      assert.equal(relay.hasAuthConfig, true);
      assert.equal((await client.relays.list({ kind: 'turn', enabled: true })).some((r) => r.id === relay.id), true);
      assert.equal((await client.relays.update(relay.id, { enabled: false })).enabled, false);
      assert.equal((await client.relays.delete(relay.id)).ok, true);

      // 5. Connections audit
      const conn = await client.connections.report({
        srcNodeId: nodeId,
        dstNodeId: nodeId,
        pathKind: 'p2p',
        status: 'active',
        capability: 'dsh',
        rttMs: 9,
      });
      assert.equal(conn.rttMs, 9);
      const connPage = await client.connections.list({ nodeId, pathKind: 'p2p', limit: 10 });
      assert.equal(connPage.total >= 1, true);
      assert.equal(connPage.connections.some((c) => c.id === conn.id), true);

      // 6. Instances & Hosts
      const host = await client.instances.registerHost({
        hostId: 'ts-host-1',
        baseUrl: 'http://127.0.0.1:19998',
        capacity: { slotsTotal: 4, slotsUsed: 0, slotsWarm: 1, activeTurns: 0, draining: false },
      });
      assert.equal(host.hostId, 'ts-host-1');
      assert.equal((await client.instances.listHosts()).some((h) => h.hostId === 'ts-host-1'), true);

      const inst = await client.instances.create({
        provider: 'sandbox_slot',
        desiredState: 'running',
        spec: { limits: { cpu_milli: 1000, memory_mib: 1024, pids: 128 }, idle_suspend_seconds: 600 },
        startNow: false,
      });
      assert.equal(inst.phase, 'suspended');
      assert.equal((await client.instances.get(inst.id)).id, inst.id);
      assert.equal((await client.instances.list({ phase: 'suspended' })).some((i) => i.id === inst.id), true);
      assert.equal((await client.instances.suspend(inst.id)).phase, 'suspended');
      assert.equal((await client.instances.stop(inst.id)).phase, 'stopped');
      assert.equal(
        client.instances.proxyUrl(inst.id, 'healthz'),
        `${baseUrl}/v1/instances/${inst.id}/proxy/healthz`,
      );
      assert.equal((await client.instances.delete(inst.id)).ok, true);

      // 7. Policies (create, list, PATCH update, capabilities en-US vs zh-CN, registerCapability, issueTicket, delete)
      const enCaps = await client.policies.listCapabilities({ acceptLanguage: 'en-US' });
      const zhCaps = await client.policies.listCapabilities({ acceptLanguage: 'zh-CN' });
      const enConnect = enCaps.find((d) => d.domain === 'mesh')?.capabilities.find((c) => c.action === 'connect');
      const zhConnect = zhCaps.find((d) => d.domain === 'mesh')?.capabilities.find((c) => c.action === 'connect');
      assert.equal(enConnect?.label, 'Connect Peer');
      assert.notEqual(zhConnect?.label, enConnect?.label);
      assert.equal(/[^\x00-\x7f]/.test(zhConnect?.label || ''), true);

      const customDom = await client.policies.registerCapability({
        domain: 'node_plugin',
        description: 'Node plugin domain',
        capabilities: [{ action: 'task:exec', label: 'Execute Task', description: 'Run plugin task' }],
      });
      assert.equal(customDom.domain, 'node_plugin');

      const rule = await client.policies.create({
        domain: 'dsh',
        subjectType: 'user',
        subjectId: member.id,
        resourceType: 'node',
        resourceId: nodeId,
        action: 'route:sidebar/files/read',
        effect: 'allow',
        conditions: { readonly: true, paths: ['/workspace'] },
      });
      assert.equal(rule.effect, 'allow');
      assert.equal((await client.policies.list({ domain: 'dsh', resourceId: nodeId })).some((r) => r.id === rule.id), true);

      const patchedRule = await client.policies.update(rule.id, {
        effect: 'deny',
        conditions: null,
        extra: { reason: 'policy update check' },
      });
      assert.equal(patchedRule.effect, 'deny');
      assert.deepEqual(patchedRule.conditions, {});
      assert.equal(patchedRule.extra?.reason, 'policy update check');

      const ticket = await client.policies.issueTicket({ nodeId, domain: 'dsh', ttlSeconds: 180 });
      assert.equal(ticket.ticket.split('.').length, 3);
      assert.equal(ticket.claims.node_id, nodeId);
      assert.equal(ticket.claims.is_owner, true);
      assert.equal(ticket.claims.domain_claims?.pep, 'dsh-gatekeeper');

      assert.equal((await client.policies.delete(rule.id)).ok, true);

      // Archive node (soft-retire)
      assert.equal((await client.nodes.archive(nodeId)).status, 'archived');
    } finally {
      if (server) {
        await server.stop();
      }
    }
  },
);
