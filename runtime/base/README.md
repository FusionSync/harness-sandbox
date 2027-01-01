# Generic Supervisor Base Runtime Image

`runtime/base/Dockerfile` builds the application-agnostic `fusion-supervisor` execution image.

## Contents

| Layer | Container Path | Notes |
|---|---|---|
| Execution binaries | `/opt/fusion/bin/{fusion-supervisor,fusion-inner-bwrap}` | Static `CGO_ENABLED=0` Go 1.23 builds |
| Node runtime | `/opt/fusion/node/` | Fixed Node.js 22 tree |
| Generic `fd3` bootstrap | `/opt/fusion/serve/bootstrap.mjs` | Zero-dependency Node.js `fd3` secret loader |
| Runtime profiles | `/opt/fusion/profiles/` | JSON Schema + `static-web` example profile |
| Empty mask file | `/opt/fusion/empty` | 0-byte `0444` file for `fusion-inner-bwrap` |

## Security Red Lines

- Runs strictly as non-root `UID 1000:1000` (`sandbox:sandbox`).
- Compatible with `readOnlyRootFilesystem: true` (writable mounts restricted to `/tmp`, `/run`, and `/var/lib/fusion/storage`).
- Strips all setuid/setgid bits across the root filesystem (`find / -xdev -perm /6000`).
- Zero application-specific workloads baked into the base image.
