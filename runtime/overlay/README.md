# runtime/overlay — Standard Open-Source Headless Overlay Protocol

Any third party (including enterprise platforms) can mount host plugins, Cordis patches, and their dependency closure read-only at `/opt/harness/overlay`. The open-source base runtime validates the overlay manifest and selects mode patches without coupling to any proprietary business logic.

## Directory Layout

```text
/opt/harness/overlay/
├── overlay-manifest.json        # Must pass overlay-manifest.schema.json validation
├── files.sha256                 # Per-file SHA-256 checksums (manifest.files.index)
├── cordis.overlay.yml           # manifest.patches[]
├── cordis.mode.<mode>.yml       # manifest.modes{}
├── node_modules/                # Plugin runtime dependencies (excluding upstream @deepseek-ai/*)
└── plugin-packs/*.dsh-plugin.zip
```

## Files

| File | Description |
|---|---|
| [`overlay-manifest.schema.json`](overlay-manifest.schema.json) | Frozen JSON Schema (draft 2020-12) |
| [`examples/overlay-manifest.example.json`](examples/overlay-manifest.example.json) | Neutral example manifest |
| [`examples/cordis.overlay.example.yml`](examples/cordis.overlay.example.yml) | Neutral example patch |

## Validation Rules (Enforced by Supervisor at Startup; Failures Return `/readyz` 503)

1. Valid against schema with `format == "harness-overlay"` and `formatVersion == 1`.
2. `engines.dsh`, `engines.node`, and `engines.harness` match the base image.
3. `platform.os`, `arch`, and `libc` match the container runtime.
4. Every file in `files.sha256`, `plugins[].sha256`, and `pluginPacks[].sha256` verifies cleanly.
5. When `requires.sandboxRunner == "bwrap"`, host capability probe must permit `bwrap`.
6. `secrets.fd3` only accepts `gatekeeperToken`, `supervisorToken`, or `internalToken`.

## Reproducible Packaging

Build tarballs deterministically with `SOURCE_DATE_EPOCH`, `tar --sort=name --mtime=@$SOURCE_DATE_EPOCH --owner=0 --group=0 --numeric-owner`, and `gzip -n -9`. Identical inputs must produce identical SHA-256 digests.
