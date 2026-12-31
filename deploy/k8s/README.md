# deploy/k8s — Node Security Profiles & Kernel Tuning

Node-level seccomp, AppArmor, and sysctl artifacts referenced by the Helm chart:

| Path | Purpose |
|---|---|
| `security/seccomp/harness-bwrap.json` | L0 Localhost seccomp profile (`RuntimeDefault` + `unshare`, `clone`, `mount`, `umount2`, `pivot_root`, `setns`) |
| `security/apparmor/harness-bwrap` | L0 AppArmor profile enabling `userns` and `mount` on Ubuntu 24.04 nodes with `apparmor_restrict_unprivileged_userns=1` |
| `node/sysctl.md` | Recommended `fs.inotify.max_user_instances`, `user.max_user_namespaces`, and kubelet `podPidsLimit` settings |

Never ship `runAsUser: 0` examples. L0 profiles require Kubernetes >= 1.33, Linux >= 6.3, and idmap-capable storage.
