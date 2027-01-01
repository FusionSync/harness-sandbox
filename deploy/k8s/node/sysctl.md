# Kubernetes Worker Node Tuning for fusion-supervisor

These node-level settings prevent resource exhaustion across multi-slot Supervisor Pods (see `docs/architecture/08-stage2-supervisor-and-fullstack-oss-spec.md` §1.6 & §1.7).

## Kernel sysctl (`/etc/sysctl.d/99-fusion-supervisor.conf`)

```ini
# Prevent inotify exhaustion from multi-slot file watchers (P7)
fs.inotify.max_user_instances = 8192
fs.inotify.max_user_watches = 1048576

# Allow nested user namespaces across concurrent slots
user.max_user_namespaces = 65536
```

Apply with:

```sh
sudo sysctl --system
```

## Kubelet `podPidsLimit`

Per-slot `RLIMIT_NPROC` is intentionally forbidden because it is shared across the node UID (T4). Configure a safe pod-level ceiling in kubelet (`podPidsLimit: 4096`) to backstop user-space watchdogs.

## L0 Profile Prerequisites

The `L0` Helm security profile (`hostUsers: false`, `procMount: Unmasked`) requires:
- Kubernetes `>= 1.33`
- Linux kernel `>= 6.3`
- Storage supporting idmapped mounts (NFS does **not** support idmap; CephFS requires kernel `>= 6.7`)
- Node-installed Localhost profiles from `deploy/k8s/security/seccomp/fusion-bwrap.json` and `deploy/k8s/security/apparmor/fusion-bwrap`
