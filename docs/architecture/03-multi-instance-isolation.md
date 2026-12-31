# 03 - 单容器多实例六道安全隔离与 Go PID-1 Supervisor

## 1. 容器内进程架构

容器原生 **PID 1** 为 **Go `harness-supervisor`**（静态二进制，常驻内存 `~15MB`）：
- 原生收割容器内僵尸子进程（`SIGCHLD` + `wait4`），处理 K8s `SIGTERM` 优雅排空；
- 每个用户槽位运行在独立进程组（PGID）与 `bwrap` 隔离树（`--die-with-parent`）中，超时或撤权时整棵进程树原子回收，零残留后台脚本。

---

## 2. 单容器六道硬隔离铁闸

1. **文件系统、PID/IPC 与 UserNS 隔离（`bwrap` + UserNS 映射）**
   - `--ro-bind / /` 与 `--ro-bind /opt/harness/runtime /opt/harness/runtime`（基础系统与运行时全只读）；
   - `--unshare-user --uid 1000 --gid 1000 --unshare-pid --unshare-ipc`（内核级隔离槽位间 `kill`/`ptrace` 与进程可见性，实例内 `ps aux` 看不见邻居与 Supervisor）；
   - `--tmpfs /tmp --size 268435456`（每槽位独立 `256MB` 内存 `/tmp`）；
   - 仅精确 `--bind` 当前沙箱专属持久化目录，邻居目录在文件系统视图中物理不存在。
2. **告别 `privileged: true` 的三档自适应（严禁静默裸奔）**
   - Go Supervisor 启动时自动探测内核能力并上报 `isolation_level`：
     - **标准生产档**：K8s 非特权 User Namespace（或最小受限 Capability / 搭配 `runtimeClassName: gvisor`）运行完整 `bwrap`；
     - **受限降级档**：老内核禁 `userns` 时，仅当显式声明 `ALLOW_LANDLOCK_FALLBACK=true` 才允许降级至 `独立非 root UID + Landlock 内核目录白名单锁 + 0700 权限`，否则直接拒绝启动报警。
3. **私有 Unix Domain Socket 物理封死 `127.0.0.1` 端口互扫**
   - Go Supervisor 与各槽位 `harness-serve` 优先通过挂载在该槽位 `0700` 私有控制目录下的 **Unix Domain Socket（`/run/harness/slot-k/serve.sock`）** 通信（叠加内存截获 Launch Token 脱敏与 32 字节常量时间校验 `SLOT_TOKEN`）；
   - 其他槽位既看不见该 Socket 文件也无权连接，彻底消灭同容器 `127.0.0.1` 端口扫描越权，同时不影响沙箱内 Agent 正常出站联网。
4. **防“吵闹邻居”单槽资源硬限流（Cgroup v2 + Rlimit）**
   - `exec` 前设置 `RLIMIT_NPROC=256`（防 Fork 炸弹）、`RLIMIT_NOFILE=4096`；
   - 在启用 Cgroup v2 委托的节点上，Go 为每个槽位建子 cgroup 限制 `memory.max` 与 `cpu.max`（兜底配 Node `--max-old-space-size`），某用户超内存仅 OOM 杀其自身子进程，绝不拖垮同容器其他用户。
5. **凭据零落盘、零进 Agent Shell 环境变量**
   - Go Supervisor 显式构造纯净 `cmd.Env` 白名单（Redis/控制面密钥对子进程不可见）；
   - 用户短期凭据经私有 Unix Socket 注入 `harness-serve` 内存，绝不写入 Agent Shell 环境变量；DSH 一次性 Launch Token 由 Go 从 stdout 管道内存截获脱敏，绝不打入容器日志。
6. **锁死沙箱提权通道**
   - 统一锁定 `workspace-write` 策略，在控制层硬拦截并拒绝一切 `danger-full-access` 提权请求。
