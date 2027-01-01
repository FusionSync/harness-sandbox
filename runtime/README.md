# runtime/ — In-Container Runtime Asset Contracts

This directory defines the `/opt/fusion/` container layout, Dockerfiles, `bootstrap.mjs`, and overlay protocol.

| Subdirectory | Container Path | Ownership | Contents |
|---|---|---|---|
| [`base/`](base/README.md) | `/opt/fusion/{node,dsh,bin,empty,base}` | Open-source base | Base & control Dockerfiles, neutral `cordis.base.yml` |
| [`serve/`](serve/README.md) | `/opt/fusion/serve/` | Open-source base | `bootstrap.mjs` `fd3` memory-only secret handoff |
| [`overlay/`](overlay/README.md) | `/opt/fusion/overlay/` (read-only mount) | Third-party / L1 mesh | `overlay-manifest.schema.json` and neutral examples |

```text
/opt/fusion/
├── node/                  # Pinned Node 22.x runtime
├── dsh/                   # Vanilla @deepseek-ai/dsh web composition
├── bin/                   # fusion-supervisor, fusion-inner-bwrap, fusion-control, optional pasta
├── empty                  # 0-byte sentinel file used for inner bwrap read-only secret masking
├── base/cordis.base.yml   # Neutral default Cordis patch
├── mesh/                  # Pre-installed L1 dsh-harness-mesh bundle
├── serve/bootstrap.mjs
└── overlay/               # Read-only mount validated against overlay-manifest.json
```

## Patch Application Order (`--patch`)

1. `/opt/fusion/base/cordis.base.yml`
2. `/opt/fusion/overlay/<manifest.patches[]>` (in order)
3. `/opt/fusion/overlay/<manifest.modes[mode]>` (if present)

## Invariants

- The base image contains only open-source components; business plugins live strictly in external overlays.
- Overlays are mounted read-only; manifest/checksum failures prevent slot startup and report `503` on `/readyz`.
- Never store SQLite databases on shared network storage; `session-query-sqlite` uses `:memory:`.
