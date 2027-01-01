# Runtime Profiles (`fusion.supervisor/v1`)

`fusion-supervisor` is a generic multi-slot executor. It has zero built-in knowledge of any specific application. Instead, every slot is launched from a declarative **Runtime Profile** conforming to [`profiles/v1/profile.schema.json`](../../profiles/v1/profile.schema.json).

## Loading External Profiles

Configure `fusion-supervisor` with:

- `FUSION_PROFILES_DIR`: OS path-list (`:`-separated on Linux/macOS) of profile directories or individual `.yaml`/`.yml`/`.json` files. Defaults to `/opt/fusion/profiles`.
- `FUSION_DEFAULT_PROFILE`: optional fallback profile name when an incoming `POST /v1/slots` request omits `profile`.

Example loading both built-in example profiles and an external application profile directory:

```bash
export FUSION_PROFILES_DIR="/opt/fusion/profiles:/etc/fusion/profiles"
export FUSION_DEFAULT_PROFILE="static-web"
```

When `fusion-control` (with `FUSION_MODULE_COMPUTE=true`) starts an instance with `spec.profile: "static-web"` (or any other loaded profile name), it forwards `profile` in `POST /v1/slots`, and `fusion-supervisor` resolves the matching profile from its registry.

## Included Example: `static-web`

[`static-web/profile.yaml`](static-web/profile.yaml) runs [`static-web/server.mjs`](static-web/server.mjs), a zero-dependency Node.js HTTP server that:

- Allocates a per-slot loopback TCP port (`ingress.type: tcp`, `port: 0`, `auth: none`).
- Serves files from the instance's `workspace` mount (`STATIC_ROOT={{.Mounts.Workspace}}`).
- Exposes `GET /healthz` for HTTP readiness checks (`healthCheck.type: http`).
- Requires zero application-specific code inside `fusion-supervisor`.
