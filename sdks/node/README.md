# @harness-sandbox/control-sdk (Node.js / TypeScript)

Strongly typed, zero-dependency TypeScript/Node.js SDK for the **`harness-control` v2** HTTP API.

Designed for Electron/Node desktop clients, DSH plugins, and TypeScript backend services. Ships dual **ESM + CJS** builds with full `.d.ts` declarations and uses native Node.js 20+ `fetch`.

## Features

- **Zero Runtime Dependencies**: Built on native `fetch`, `AbortController`, and `URLSearchParams` (Node.js 20+).
- **Full 7-Domain Parity**: 1:1 coverage with `harness-control` Gin routes and `api/openapi/control-v1.yaml` (`auth`, `users`, `nodes`, `relays`, `connections`, `instances`, `policies`).
- **Flexible Auth**: Static `token`, mutable `setToken()`, or async `getToken: () => Promise<string>` callback for seamless desktop/service token refresh.
- **First-Class Localization**: Configurable default `acceptLanguage` (`en-US` / `zh-CN`) with per-call `options.acceptLanguage` overrides.
- **Typed Error Handling**: `HarnessAPIError` exposing `status`, `code`, `message`, and parsed `details`.

## Installation

```bash
cd sdks/node
npm ci
npm run build
```

## Quick Start

```ts
import { HarnessControlClient, isHarnessAPIError } from '@harness-sandbox/control-sdk';

const client = new HarnessControlClient({
  baseUrl: 'http://127.0.0.1:8080',
  acceptLanguage: 'en-US',
  timeoutMs: 15_000,
});

const status = await client.auth.setupStatus();
const session = status.initialized
  ? await client.auth.login({ username: 'admin', password: 'ChangeMe123!' })
  : await client.auth.setup({
      username: 'admin',
      password: 'ChangeMe123!',
      displayName: 'Platform Admin',
    });

client.setToken(session.token);

const me = await client.auth.me();
console.log(`Signed in as ${me.displayName} (${me.platformRole})`);

// Create a suspended sandbox_slot instance
const inst = await client.instances.create({
  provider: 'sandbox_slot',
  desiredState: 'running',
  spec: {
    limits: { cpu_milli: 2000, memory_mib: 2048, pids: 256 },
    idle_suspend_seconds: 1800,
  },
  startNow: false,
});
console.log('Proxy URL:', client.instances.proxyUrl(inst.id, 'healthz'));

// Manage policies (including PATCH /v1/policies/:id)
const rule = await client.policies.create({
  domain: 'dsh',
  subjectType: 'user',
  subjectId: me.id,
  resourceType: 'node',
  resourceId: '*',
  action: 'route:sidebar/files/read',
  effect: 'allow',
  conditions: { readonly: true },
});

const updated = await client.policies.update(rule.id, {
  effect: 'deny',
  conditions: null,
});
console.log('Updated policy effect:', updated.effect);

// Per-call Accept-Language override and typed error inspection
try {
  await client.nodes.get('00000000-0000-0000-0000-000000000000', {
    acceptLanguage: 'zh-CN',
  });
} catch (err) {
  if (isHarnessAPIError(err)) {
    console.error(`[${err.status} ${err.code}] ${err.message}`);
  }
}
```

## Dynamic Token Provider (Electron / Long-Running Services)

```ts
const client = new HarnessControlClient({
  baseUrl: 'https://control.example.com',
  getToken: async () => tokenStore.getValidAccessToken(),
});
```

## Resource Coverage

- `client.healthz()`, `client.readyz()`
- `client.auth`: `setupStatus`, `setup`, `login`, `me`, `changePassword`
- `client.users`: `list`, `create`, `get`, `update`, `resetPassword`, `upsertExternal`
- `client.nodes`: `list`, `get`, `update`, `archive`, `startPairing`, `exchangePairing`
- `client.relays`: `list`, `create`, `update`, `delete`
- `client.connections`: `list`, `report`
- `client.instances`: `list`, `create`, `get`, `delete`, `start`, `suspend`, `stop`, `proxyUrl`, `listHosts`, `registerHost`, `heartbeatHost`
- `client.policies`: `list`, `create`, `update`, `delete`, `listCapabilities`, `registerCapability`, `issueTicket`

## Verification Commands

```bash
npm run typecheck
npm run build
npm test

# Include live E2E against a compiled harness-control binary:
HARNESS_CONTROL_BIN=/path/to/harness-control npm test
```
