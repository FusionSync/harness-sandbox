# 04 - 存储规范（零 SQLite 进 NFS）、个人云盘互通与跨容器漂移防脑裂

## 1. 源码实查基线与「零 SQLite 进 NFS」铁律

经对 DSH `0.2.2` 与全部 `harness-mesh` / 叠加包插件源码核查确认：
- **权威状态 0 落盘 SQLite**：对话历史为 `<DSH_HOME>/sessions/<encoded-cwd>/<id>/session.v4.jsonl.zstd`（Zstd 压缩追加式 JSONL），配置/凭据为 YAML，工作区/定时任务与全部平台插件业务域均为 `dsh-storage-json` 产出的 `<DSH_HOME>/storages/*.json`（临时文件原子 `rename`）；
- **唯一 SQLite 模块 `@deepseek-ai/dsh-session-query-sqlite`** 仅为可随时从 JSONL 重建的 FTS5 派生全文检索索引，默认 `path: ":memory:"` 纯内存运行。
- **架构铁律**：
  1. 任何派生检索索引（`dsh-session-query-sqlite`、`session_projcache`）与包管理器碎缓存（`/tmp`、`~/.npm`、`~/.cache/{pip,uv}`）一律放在**内存或容器本地高速临时盘**，绝不写 NFS；
  2. 共享持久化卷（NFS / CephFS）仅存储纯文件（`.jsonl.zstd`、`.json`、`.yaml`、用户项目源码与云盘文件），严禁在持久化层启用 `dsh-storage-sqlite`；
  3. 外围 Go `harness-control` 自身业务与调度元数据直接存集群 **PostgreSQL + Redis**。

---

## 2. 目录结构契约（开源中立 + 内部模式 C 映射）

- **实例内固定路径（防止 `encoded-cwd` 变化导致历史会话失联）**：
  - `/home/sandbox/.dsh`（`DSH_HOME`）
  - `/home/sandbox/workspace`（固定 `cwd`）
  - `/home/sandbox/clouddrive`（可选声明式共享挂载卷 `sharedMounts`）
- **共享存储物理分桶（RWX：先接 `nfs-storage` `nfsvers=4.1,hard,noatime`，平滑演进至 Rook CephFS）**：
  ```text
  /mnt/harness-storage/
  ├── sandboxes/                                # 【单写者独占区】按沙箱实例物理隔离
  │   ├── host_<tenant>_<user>_<envId>/         # 个人云主机池 (envId 支持一人多机)
  │   │   ├── .harness-lock.json                # 目录排他心跳锁 + 单调递增 fencing_epoch
  │   │   ├── dsh-home/   ──bind──► /home/sandbox/.dsh
  │   │   └── workspace/  ──bind──► /home/sandbox/workspace
  │   └── agent_<tenant>_<user>_<convId>/       # 自主智能体托管池 (独立状态库，不与个人云主机争锁)
  │       ├── dsh-home/   ──bind──► /home/sandbox/.dsh
  │       └── workspace/  ──bind──► /home/sandbox/workspace
  └── shared/clouddrive/<tenant>/<user>/        # 【多实例并发共享区】仅纯业务文件，双池实时互通
                          ──bind──► /home/sandbox/clouddrive
  ```

---

## 3. UserNS 零 `chown` 秒级漂移 + 双锁防脑裂

1. **零 `chown` 秒级跨容器挂载**：
   - NFS 物理磁盘上所有沙箱目录统一归属固定非特权存储 UID（如 `10000:10000`，`0700`）；
   - 无论漂移到哪个 Pod、哪个槽位号，Go Supervisor 均通过 `bwrap --unshare-user --uid 1000 --gid 1000` 映射统一内部视图，**彻底免除跨槽位递归 `chown -R`**，大目录秒级唤醒。
2. **双层单写者防脑裂（Redis 租约锁 + 目录 `.harness-lock.json` + Fencing 自杀）**：
   - **第 1 层（Redis 租约锁）**：Go `harness-control` 原子签发带单调递增 `epoch` 的 30s 租约，Go `harness-supervisor` 每 10s 续期；**连续 2 次续期失败立即在本地强杀该槽位进程组（Fencing 自保）**；
   - **第 2 层（目录 `.harness-lock.json` 心跳锁）**：新 Pod 挂载前核验目录锁文件中的 `podId + bootId + epoch + heartbeatAt`；若发现其他 Pod 在 35s 内仍有鲜活心跳则拒绝强抢，双保险 100% 杜绝并发覆盖 `.jsonl.zstd` 与 `.json`。
3. **配额治理**：NFS 阶段由 Go Supervisor 后台巡检目录字节/文件数实施软硬阈值控制；切至 Rook CephFS 后直接写入 `ceph.quota.max_bytes` / `ceph.quota.max_files` 原生扩展属性实现内核级 `ENOSPC` 硬配额。
