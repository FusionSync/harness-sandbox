# deploy/helm/fusion-supervisor — Helm Chart

Kubernetes Helm chart packaging `fusion-control`, `fusion-supervisor`, optional `relay` / `coturn` deployments, and shared RWX storage.

## Components

| Component | Workload | Default | Notes |
|---|---|---|---|
| `control` | Deployment (>= 2 replicas, stateless) | Enabled | `fusion-control` on `:8080` |
| `supervisor` | Deployment (multi-slot Pods) | Enabled | `fusion-supervisor` PID 1 with headless Service |
| `relay` | Deployment | Disabled | libp2p `circuit-relay-v2` node |
| `coturn` | Deployment / `hostNetwork` | Disabled | `use-auth-secret` TURN server |
| `storage` | RWX PVC (NFS / CephFS) | Enabled | Shared storage mounted to `FUSION_STORAGE_ROOT` |

## Security Profiles (`supervisor.securityProfile`)

| Profile | `securityContext` |
|---|---|
| `L1` (default) | `privileged: true`, `runAsUser: 1000`, `runAsGroup: 1000`, `runAsNonRoot: true`, `readOnlyRootFilesystem: true` |
| `L0` | `hostUsers: false`, `procMount: Unmasked`, `seccompProfile: Localhost`, `appArmorProfile: Localhost`, `runAsUser: 1000`, `capabilities.drop: [ALL]` (requires Kubernetes >= 1.33, Linux >= 6.3, and idmap-capable volumes) |

## Invariants

- Never run any container with `runAsUser: 0`.
- Never use RWO PVCs for multi-host sandbox storage.
- All secrets come from `existingSecret` references; `values.yaml` contains zero hardcoded credentials.
- Validate with `helm lint deploy/helm/fusion-supervisor` and `helm template fusion-supervisor deploy/helm/fusion-supervisor`.
