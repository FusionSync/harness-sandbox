#!/usr/bin/env node
/**
 * Live E2E test verifying external DSH plugin dynamic capability registration
 * against a live harness-control running with HARNESS_ENABLE_DSH_EXTENSION=false.
 *
 * Usage:
 *   HARNESS_CONTROL_BIN=/tmp/harness-control ESBUILD_BIN=... node packages/harness-mesh/scripts/verify-dsh-dynamic-capabilities.mjs
 */

import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { createHash, generateKeyPairSync, randomBytes, sign } from 'node:crypto'
import fs from 'node:fs'
import net from 'node:net'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const MESH_ROOT = path.resolve(__dirname, '..')
const REPO_ROOT = path.resolve(MESH_ROOT, '../..')

function findBin(envKey, fallbackName) {
  const fromEnv = process.env[envKey]?.trim()
  if (fromEnv && fs.existsSync(fromEnv)) return fromEnv
  try {
    const resolved = execFileSync('which', [fallbackName], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).trim()
    if (resolved) return resolved
  } catch {
    // ignore
  }
  return null
}

function findFreePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer()
    srv.unref()
    srv.on('error', reject)
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address()
      srv.close(() => resolve(addr.port))
    })
  })
}

async function waitForHealthz(baseUrl, timeoutMs = 15_000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    try {
      const res = await fetch(`${baseUrl}/healthz`)
      if (res.ok) return
    } catch {
      // retry
    }
    await new Promise((r) => setTimeout(r, 100))
  }
  throw new Error(`Timed out waiting for ${baseUrl}/healthz`)
}

async function registerLiveNode(baseUrl, token) {
  const { publicKey, privateKey } = generateKeyPairSync('ed25519')
  const spkiDer = publicKey.export({ type: 'spki', format: 'der' })
  const rawPub = spkiDer.subarray(spkiDer.length - 32)
  const deviceNetId = `dn_${createHash('sha256').update(rawPub).digest('hex').slice(0, 32)}`
  const pubB64 = rawPub.toString('base64')

  const chRes = await fetch(`${baseUrl}/v1/mesh/devicenet/challenge`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify({ device_net_id: deviceNetId, public_key: pubB64 }),
  })
  assert.equal(chRes.status, 200)
  const { nonce } = await chRes.json()
  const signature = sign(null, Buffer.from(nonce, 'base64'), privateKey).toString('base64')

  const regRes = await fetch(`${baseUrl}/v1/mesh/devicenet/register`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify({
      terminal_id: `term-${randomBytes(4).toString('hex')}`,
      device_net_id: deviceNetId,
      public_key: pubB64,
      nonce,
      signature,
      boot_id: `boot-${randomBytes(4).toString('hex')}`,
      display_name: 'Dynamic DSH Test Node',
    }),
  })
  assert.equal(regRes.status, 200)
  const reg = await regRes.json()
  return reg.node_id
}

async function main() {
  const esbuildBin = findBin('ESBUILD_BIN', 'esbuild')
    || path.join(REPO_ROOT, 'sdks/node/node_modules/.bin/esbuild')
  if (!fs.existsSync(esbuildBin)) {
    throw new Error('esbuild binary not found; set ESBUILD_BIN')
  }

  const controlBin = process.env.HARNESS_CONTROL_BIN?.trim()
  if (!controlBin || !fs.existsSync(controlBin)) {
    throw new Error('HARNESS_CONTROL_BIN is required and must point to compiled harness-control binary')
  }

  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'harness-dsh-dyn-'))
  const bundleOut = path.join(tmpDir, 'policy-capabilities.mjs')
  execFileSync(
    esbuildBin,
    [
      path.join(MESH_ROOT, 'harness-gatekeeper/src/host/policy-capabilities.ts'),
      '--bundle',
      '--format=esm',
      '--platform=node',
      '--target=node22',
      `--outfile=${bundleOut}`,
    ],
    { stdio: 'inherit' },
  )

  const { DSH_POLICY_CAPABILITY_SPEC, registerDshPolicyCapabilities } = await import(
    pathToFileURL(bundleOut).href
  )

  const port = await findFreePort()
  const baseUrl = `http://127.0.0.1:${port}`
  const proc = spawn(controlBin, [], {
    env: {
      ...process.env,
      HARNESS_CONTROL_LISTEN_ADDR: `127.0.0.1:${port}`,
      HARNESS_CONTROL_PUBLIC_BASE_URL: baseUrl,
      HARNESS_CONTROL_DB_DRIVER: 'sqlite',
      HARNESS_CONTROL_DB_DSN: ':memory:',
      HARNESS_CONTROL_JWT_SECRET: 'dyn-dsh-e2e-jwt-secret-32-bytes!!',
      HARNESS_ENABLE_DSH_EXTENSION: 'false',
    },
    stdio: ['ignore', 'pipe', 'pipe'],
  })

  let stderrBuf = ''
  proc.stderr.on('data', (chunk) => {
    stderrBuf += chunk.toString()
  })

  try {
    await waitForHealthz(baseUrl)

    // 1. Setup admin
    const setupRes = await fetch(`${baseUrl}/v1/auth/setup`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: 'admin', password: 'AdminPass123!', displayName: 'Admin' }),
    })
    assert.equal(setupRes.status, 201)
    const { token: adminToken } = await setupRes.json()

    // 2. Verify bare base exposes ONLY compute & mesh (0 dsh)
    const capsBeforeRes = await fetch(`${baseUrl}/v1/policy/capabilities`, {
      headers: { Authorization: `Bearer ${adminToken}` },
    })
    assert.equal(capsBeforeRes.status, 200)
    const capsBefore = await capsBeforeRes.json()
    const domainNamesBefore = capsBefore.domains.map((d) => d.domain)
    assert.deepEqual(domainNamesBefore, ['compute', 'mesh'])

    // 3. Register a node and verify omitting domain on /v1/policy/ticket returns 400
    const nodeId = await registerLiveNode(baseUrl, adminToken)
    const missingDomainRes = await fetch(`${baseUrl}/v1/policy/ticket`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${adminToken}` },
      body: JSON.stringify({ nodeId }),
    })
    assert.equal(missingDomainRes.status, 400)

    // 4. Call registerDshPolicyCapabilities from harness-gatekeeper twice (idempotent upsert!)
    const reg1 = await registerDshPolicyCapabilities(baseUrl, adminToken)
    const reg2 = await registerDshPolicyCapabilities(baseUrl, adminToken)
    assert.equal(reg1.domain, 'dsh')
    assert.equal(reg1.capabilities.length, DSH_POLICY_CAPABILITY_SPEC.capabilities.length)
    assert.equal(reg2.capabilities.length, DSH_POLICY_CAPABILITY_SPEC.capabilities.length)

    // 5. Verify dsh is now exposed in GET /v1/policy/capabilities
    const capsAfterRes = await fetch(`${baseUrl}/v1/policy/capabilities`, {
      headers: { Authorization: `Bearer ${adminToken}` },
    })
    assert.equal(capsAfterRes.status, 200)
    const capsAfter = await capsAfterRes.json()
    assert.deepEqual(
      capsAfter.domains.map((d) => d.domain),
      ['compute', 'dsh', 'mesh'],
    )

    // 6. Create member + dsh rule + issue signed ticket for dynamically registered dsh domain
    const memberRes = await fetch(`${baseUrl}/v1/users`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${adminToken}` },
      body: JSON.stringify({ username: 'guest', password: 'GuestPass123!', displayName: 'Guest' }),
    })
    assert.equal(memberRes.status, 201)
    const member = await memberRes.json()
    const guestLoginRes = await fetch(`${baseUrl}/v1/auth/login`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: 'guest', password: 'GuestPass123!' }),
    })
    const { token: guestToken } = await guestLoginRes.json()

    const ruleRes = await fetch(`${baseUrl}/v1/policies`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${adminToken}` },
      body: JSON.stringify({
        source: 'owner',
        domain: 'dsh',
        subjectType: 'user',
        subjectId: member.id,
        resourceType: 'node',
        resourceId: nodeId,
        action: 'route:sidebar/files/read',
        effect: 'allow',
        conditions: { paths: ['/workspace/docs'], readonly: true },
      }),
    })
    assert.equal(ruleRes.status, 200)

    const ticketRes = await fetch(`${baseUrl}/v1/policy/ticket`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${guestToken}` },
      body: JSON.stringify({ nodeId, domain: 'dsh', ttlSeconds: 180 }),
    })
    assert.equal(ticketRes.status, 200)
    const ticketBody = await ticketRes.json()
    assert.equal(ticketBody.ticket.split('.').length, 3)
    assert.equal(ticketBody.claims.domain, 'dsh')
    assert.deepEqual(ticketBody.claims.allow, ['route:sidebar/files/read'])
    assert.deepEqual(ticketBody.claims.conditions.paths, ['/workspace/docs'])
    assert.equal(ticketBody.claims.conditions.readonly, true)

    console.log(
      '[verify-dsh-dynamic-capabilities] PASS: HARNESS_ENABLE_DSH_EXTENSION=false bare base + registerDshPolicyCapabilities + rule + Ed25519 ticket verified!',
    )
  } finally {
    if (proc.exitCode === null) {
      proc.kill('SIGTERM')
      await new Promise((resolve) => {
        const timer = setTimeout(() => {
          proc.kill('SIGKILL')
          resolve()
        }, 5000)
        proc.once('exit', () => {
          clearTimeout(timer)
          resolve()
        })
      })
    }
    fs.rmSync(tmpDir, { recursive: true, force: true })
    if (stderrBuf && process.env.DEBUG) {
      console.error(stderrBuf)
    }
  }
}

main().catch((err) => {
  console.error(err)
  process.exit(1)
})
