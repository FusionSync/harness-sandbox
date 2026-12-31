# 04 — Storage Specification (Zero SQLite on NFS), Cloud Drive & Split-Brain Prevention

## 1. Zero SQLite on Shared Storage

Source inspection of `@deepseek-ai/dsh` and `harness-mesh` confirms:
- **Zero authoritative SQLite files**: session logs are append-only Zstd-compressed JSONL (`session.v4.jsonl.zstd`), configs are YAML, and structured plugin domains use atomic-rename JSON files.
- **Derived search indexes only**: `@deepseek-ai/dsh-session-query-sqlite` is a rebuildable FTS5 index pinned to `path: ":memory:"`.
- **Storage invariants**:
  1. Keep all derived search indexes and package-manager caches (`/tmp`, `~/.npm`, `~/.cache/{pip,uv}`) in memory or ephemeral local tmpfs—never on NFS.
  2. Store only plain files (`.jsonl.zstd`, `.json`, `.yaml`, user workspaces, cloud drive files) on shared RWX storage.
  3. Store all control-plane metadata in **PostgreSQL 16 + Redis 7**.

## 2. Directory Contract

- **Fixed in-slot paths** (so `encoded-cwd` stays stable across host migrations):
  - `/home/sandbox/.dsh` (`DSH_HOME`)
  - `/home/sandbox/workspace` (working directory)
  - `/home/sandbox/clouddrive` (optional declarative shared mount)
- **Physical storage layout**:
  ```text
  /var/lib/harness/storage/
  ├── sandboxes/
  │   └── <instance-id>/
  │       ├── .harness-lock.json   # Directory lock + monotonic fencing epoch
  │       ├── dsh-home/   ──bind──► /home/sandbox/.dsh
  │       └── workspace/  ──bind──► /home/sandbox/workspace
  └── shared/clouddrive/<user-id>/ ──bind──► /home/sandbox/clouddrive
  ```

## 3. Zero-`chown` Fast Drift & Dual-Lock Split-Brain Prevention

1. **Fixed UID `1000:1000` (Zero `chown -R`)**: every sandbox directory is owned by UID/GID `1000:1000` (`0700`), enabling instant mount across any host container without recursive ownership rewrites.
2. **Dual-Lock Single-Writer Fencing**:
   - **Layer 1 (Redis `go-redis/v9` atomic lease + DB CAS `instances.lease_epoch`)**: `harness-control` issues a monotonic fencing epoch via Lua script and CAS `UPDATE instances SET lease_epoch = ... WHERE id = ? AND lease_epoch = ?`.
   - **Layer 2 (Storage `.harness-lock.json`)**: `harness-supervisor` verifies and persists the epoch in `.harness-lock.json`; any stale holder attempting `Ensure` with an older epoch is deterministically rejected with `stale_epoch`.
