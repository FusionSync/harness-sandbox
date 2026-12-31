# 05 — Lifecycle State Machine, Click-to-Wake & Future Scaling Design

> Note: KEDA autoscaling endpoints (`/v1/scaler/metrics`, `/v1/autoscale/deletion-costs`) are intentionally deferred in v2 while focusing on fixed-container multi-isolated DSH hosts. See [10-v2-clean-6table-and-extensible-policy-spec.md](10-v2-clean-6table-and-extensible-policy-spec.md).

## 1. Dual-State Lifecycle Model (PostgreSQL `desired_state` vs `phase`)

- **Desired State (`instances.desired_state`)**: `running` (eligible for on-demand Click-to-Wake) or `stopped` (explicitly shut down).
- **Observed Phase (`instances.phase`)**:
  - `pending` / `suspended` (zero compute footprint, storage preserved) -> incoming signal or proxy traffic triggers `WakeHook` (`~1.5s` SLA: single-writer lease + CAS `lease_epoch` bump + supervisor slot boot + UDS readiness) -> `running`.
  - Idle timeout with verified `activeTurns == 0` -> graceful drain -> `suspended` (preserving `desired_state = 'running'`).
  - `DELETE /v1/instances/:id` -> `<2s` forced WS close (`1008`), slot revocation, lease release, and **archival of the loosely linked node (`nodes.status = 'archived'`)**.

## 2. Client-Side Click-to-Wake Flow

- Suspended instances remain visible in the peer directory (`presence = 'suspended'`).
- When a client dials or sends a signaling `offer` to the instance's linked node (`instances.node_id == target.id`), `harness-control` intercepts the signal via `WakeHook`, returns `202 Accepted` (`waking: true`), holds the envelope, boots the slot on a registered fixed-container `harness-supervisor`, and flushes the held envelope with the fresh `targetBootId` the moment the slot completes `/devicenet/ready`.

## 3. Reserved Multi-Provider Extension Points

`instances.provider` ships with `sandbox_slot` fully implemented and reserves clean driver interfaces for `k8s_container` and `cloud_vm` in future phases without schema changes.
