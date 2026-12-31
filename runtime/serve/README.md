# runtime/serve — `bootstrap.mjs` Headless Entrypoint Contract

`bootstrap.mjs` is preloaded before DSH via `node --import /opt/harness/serve/bootstrap.mjs` and handles three focused responsibilities:

1. **`fd3` memory-only secret handoff**: synchronously reads file descriptor `3` until EOF, parses JSON:
   ```json
   {"v":1,"gatekeeperToken":"...","supervisorToken":"...","internalToken":"...","socket":"/run/harness/slot/gatekeeper.sock"}
   ```
   stores a frozen object at `globalThis[Symbol.for('harness.secrets')]`, and immediately closes fd `3`. Invalid version or malformed JSON exits with code `78`. If fd `3` is absent (local `standalone_pair` dev), initialization is skipped.
2. **Process title**: sets `process.title = 'harness-serve'`.
3. **Crash reporting**: hooks `uncaughtException` and `unhandledRejection`, logs redacted diagnostics, and exits non-zero so `harness-supervisor` handles recovery.

## Consumers

| Consumer | Secrets Read |
|---|---|
| `harness-gatekeeper` | `gatekeeperToken`, `supervisorToken`, `socket` |
| `harness-headless-control` | `internalToken` |

Precedence order: explicit `config` > `globalThis[Symbol.for('harness.secrets')]` > environment variables (local dev fallback only).

## Invariants

- Tokens must never appear in environment variables, CLI arguments, logs, or files on disk.
- Secrets are never exposed as enumerable properties on `globalThis` (Symbol key only).
- After bootstrap runs, `/proc/<pid>/fd/3` is closed and `/proc/<pid>/environ` contains zero tokens.
