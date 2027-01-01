# runtime/serve — `bootstrap.mjs` Headless Entrypoint Contract

`bootstrap.mjs` is preloaded before DSH via `node --import /opt/fusion/serve/bootstrap.mjs` and handles three focused responsibilities:

1. **`fd3` memory-only secret handoff**: synchronously reads file descriptor `3` until EOF, parses JSON:
   ```json
   {"v":1,"gatekeeperToken":"...","supervisorToken":"...","internalToken":"...","socket":"/run/fusion/slot/gatekeeper.sock"}
   ```
   stores a frozen object at `globalThis[Symbol.for('fusion.secrets')]`, and immediately closes fd `3`. Invalid version or malformed JSON exits with code `78`. If fd `3` is absent (local `standalone_pair` dev), initialization is skipped.
2. **Process title**: sets `process.title = 'fusion-serve'`.
3. **Crash reporting**: hooks `uncaughtException` and `unhandledRejection`, logs redacted diagnostics, and exits non-zero so `fusion-supervisor` handles recovery.

## Consumers

| Consumer | Secrets Read |
|---|---|
| `fusion-gatekeeper` | `gatekeeperToken`, `supervisorToken`, `socket` |
| `fusion-headless-control` | `internalToken` |

Precedence order: explicit `config` > `globalThis[Symbol.for('fusion.secrets')]` > environment variables (local dev fallback only).

## Invariants

- Tokens must never appear in environment variables, CLI arguments, logs, or files on disk.
- Secrets are never exposed as enumerable properties on `globalThis` (Symbol key only).
- After bootstrap runs, `/proc/<pid>/fd/3` is closed and `/proc/<pid>/environ` contains zero tokens.
