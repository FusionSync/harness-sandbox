# harness-headless-control

> L1 open-source DSH plugin (host) · Overview: [../README.md](../README.md)

## Responsibility

Neutral headless control endpoints for cloud sandbox slots: `/internal/control/{auth,runtime-state,drain,sessions/:id/bootstrap}`, `fd3`-backed internal token authentication, active turn/terminal runtime tracking, JSON session bootstrap persistence with parent-child lineage inheritance, and the `present_files` helper.

## Contracts

Emits `harness/credentials-injected` and `harness/session-bootstrapped` (with opaque `pluginContext`), provides `ctx.harnessSessionContext.resolve(sessionId)`, and serves `RuntimeState` to `harness-supervisor`.

## Allowed Dependencies

`harness-shared`, `harness-account`.

## Constraints

- Zero proprietary dependencies or platform-specific identifiers.
- Never persist session bootstrap state to SQLite on shared storage.
