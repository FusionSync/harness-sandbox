# Generic `fd3` Secret Bootstrap (`bootstrap.mjs`)

`bootstrap.mjs` is an optional zero-dependency Node.js (`>= 22`) preload script (`node --import /opt/fusion/serve/bootstrap.mjs`) for profiles that use `secrets.fd3.enabled: true`.

## Responsibilities

1. **Read & close `fd 3` once**: Reads the single-use JSON payload written by `fusion-supervisor` to anonymous pipe file descriptor 3 and immediately calls `fs.closeSync(3)` so child processes cannot re-read it.
2. **Freeze onto non-enumerable symbol**: Validates `v === 1` and defines `globalThis[Symbol.for('fusion.secrets')]` as a frozen, non-enumerable, non-configurable object containing all fields declared by the profile's `secrets.fd3.fields`.
3. **Scrub uncaught errors**: Installs `uncaughtException` and `unhandledRejection` handlers that redact all delivered secret literals plus generic `token=`, `Bearer`, `Cookie:`, and optional `FUSION_BOOTSTRAP_REDACT_PATTERNS` matches before writing to `stderr`.
