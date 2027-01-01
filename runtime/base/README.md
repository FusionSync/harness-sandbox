# runtime/base — Open-Source Base Image Specification

## Image Layers (`Dockerfile` & `Dockerfile.control`)

| Layer | Contents | Notes |
|---|---|---|
| OS | `debian:bookworm-slim` | `ca-certificates`, `git`, `bubblewrap >= 0.9` (non-setuid), optional `passt` (`pasta`) |
| Node | `/opt/fusion/node` (pinned Node 22.x) | Stripped of dev package managers |
| DSH | `/opt/fusion/dsh` (`@deepseek-ai/dsh` web composition) | Includes native addons |
| Fusion | `/opt/fusion/bin/{fusion-supervisor,fusion-inner-bwrap,fusion-control}`, `/opt/fusion/serve/bootstrap.mjs`, `/opt/fusion/empty`, `/opt/fusion/base/cordis.base.yml` | Static `CGO_ENABLED=0` Go 1.23 builds |
| L1 Plugins | `/opt/fusion/mesh/` | Open-source `dsh-harness-mesh` overlay bundle |

## Hard Security Requirements

- Runs strictly as non-root `USER 1000:1000`; strips all setuid/setgid bits (`find / -xdev -perm /6000 -type f -exec chmod a-s {} +`).
- Fully compatible with `readOnlyRootFilesystem: true` (writable paths limited to `/tmp`, `/run`, and storage mounts).
- No `tini` needed: `fusion-supervisor` acts directly as PID 1 with `PR_SET_CHILD_SUBREAPER`.

## Verification

- `find / -xdev -perm /6000` inside the built image returns empty.
- `bwrap --version` >= 0.9 with no setuid bit.
- Starting under the L1 security profile probes `isolationLevel=L1`.
