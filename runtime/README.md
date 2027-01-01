# Runtime Assets

This directory contains the generic execution runtime image and bootstrap assets for `fusion-supervisor`.

| Directory | Container Path | Purpose |
|---|---|---|
| [`base/`](base/README.md) | `/opt/fusion/{bin,node,profiles,empty}` | Generic multi-stage base image (`fusion-supervisor` + `fusion-inner-bwrap` + Node 22 + `static-web` example profile) |
| [`serve/`](serve/README.md) | `/opt/fusion/serve/bootstrap.mjs` | Optional zero-dependency Node.js `fd3` secret bootstrap helper |

## On-Disk Layout (`/opt/fusion`, root-owned `0555`/`0444` read-only)

```text
/opt/fusion/
├── bin/
│   ├── fusion-supervisor       # PID 1 multi-slot executor
│   └── fusion-inner-bwrap      # Inner sandbox masking wrapper
├── node/                       # Fixed Node.js 22 runtime
├── serve/
│   └── bootstrap.mjs           # Generic fd3 secret reader & scrubber
├── profiles/
│   ├── profile.schema.json     # fusion.supervisor/v1 JSON Schema
│   └── static-web/             # Built-in generic example profile
├── base/                       # Reserved for derived application image base configs
├── overlay/                    # Reserved for read-only application overlays
└── empty                       # 0-byte 0444 file used by fusion-inner-bwrap --ro-bind
```

Application-specific images extend `fusion-supervisor/runtime` by adding their workload binaries and placing one or more `fusion.supervisor/v1` YAML profiles under `/opt/fusion/profiles` (or mounting external profile directories configured via `FUSION_PROFILES_DIR`).
