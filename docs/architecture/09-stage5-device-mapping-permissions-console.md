# 09 — Historical Stage 5 Notes (Superseded by v2 Clean 6-Table Spec)

> **Status**: Superseded by [10-v2-clean-6table-and-extensible-policy-spec.md](10-v2-clean-6table-and-extensible-policy-spec.md).
> Kept as a brief architectural evolution record explaining how the project converged onto the final v2 design.

## Key Design Decisions Carried Forward into v2

1. **Cryptographic Device Identity (`device_net_id == derive(public_key)`)**:
   - Every node registration verifies a single-use Ed25519 challenge signature and enforces:
     ```text
     rawPub        = 32-byte Ed25519 public key
     device_net_id = "dn_" + hex(sha256(rawPub))[:32]
     ```
   - Matches `packages/harness-mesh/harness-shared/src/device-identity.ts` byte-for-byte.
2. **Deny-Overrides Source-Prioritized Policy Engine**:
   - Simplified and generalized in v2 into the `policy_rules` table with three explicit priority tiers (`admin=100 > external=50 > owner=10`), open `domain` and `action` strings (supporting built-in `mesh`/`compute`/`dsh` plus dynamically registered custom domains via `/v1/policy/capabilities`), strictest `conditions` intersection, and Ed25519 signed PEP tickets (`/v1/policy/ticket`).
3. **Simplifications Adopted in v2**:
   - Removed `namespace`, `external_id` on `nodes`/`instances`, embedded `/console` UI, and KEDA autoscaling endpoints to achieve a minimal, high-clarity 6-table PostgreSQL 16 core backed by mature Go libraries (GORM, `goose/v3`, Gin, `go-redis/v9`, `gorilla/websocket`, `jwt/v5`, `bcrypt`, UUIDv7).
   - Replaced hard node deletion with archival (`nodes.status = 'archived'`) so connection audit trails in `connection_records` remain intact forever.
