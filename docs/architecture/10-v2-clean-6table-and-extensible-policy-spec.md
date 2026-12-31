# 10 — v2 Clean 6-Table PostgreSQL Architecture, Mature Go Stack & Extensible Policy Center

> This specification is the authoritative v2 architecture document for `harness-control`. It supersedes earlier zero-dependency stdlib constraints, multi-tenant `namespace` columns, and KEDA autoscaling endpoints for the current phase.

---

## 1. Engineering Principles & Open-Source Stack

1. **Adopt mature, mainstream Go infrastructure libraries (no hand-rolled plumbing)**:
   - **Database & ORM**: `gorm.io/gorm`, `gorm.io/driver/postgres`, and `gorm.io/datatypes` targeting **PostgreSQL 16** in production (with pure-Go `github.com/glebarez/sqlite` for unit tests and zero-external-DB local dev).
   - **Schema Migrations**: `github.com/pressly/goose/v3` with explicit versioned SQL files under `migrations/{postgres,sqlite}/*.sql` embedded via `//go:embed` as the single source of truth. **GORM `AutoMigrate` is strictly forbidden in production.**
   - **HTTP & Validation**: `github.com/gin-gonic/gin` + `github.com/go-playground/validator/v10`.
   - **Redis**: `github.com/redis/go-redis/v9` for atomic Lua single-writer leases, distributed locks, pairing codes, and live node presence/endpoints caching.
   - **Auth, Crypto, WebSocket & IDs**: `github.com/golang-jwt/jwt/v5`, `golang.org/x/crypto/bcrypt`, `github.com/gorilla/websocket`, and `github.com/google/uuid` (`uuid.NewV7()`).
2. **Focus on fixed-container multi-isolated DSH slots and general-purpose DeviceNet networking**:
   - `cmd/harness-supervisor` remains stable and unchanged in its isolation guarantees (outer `bubblewrap`, inner DSH sandbox, `0600` Gatekeeper UDS, `fd3` memory-only secret handoff, and `.harness-lock.json` CAS fencing).
   - Autoscaling endpoints (`/v1/scaler/metrics`, `/v1/autoscale/deletion-costs`) are deferred from this phase; fixed host containers report live slot occupancy and memory headroom via `/v1/hosts/{register,heartbeat}`.
3. **Unidirectional IDs, zero `namespace`, and archival retention**:
   - All tables omit `namespace`. Neither `nodes` nor `instances` stores `external_id`; external business platforms reference our UUIDv7 primary keys. Only `users` retains `(auth_provider, auth_subject)` for O(1) OIDC/external identity mapping.
   - **Retired nodes are never hard-deleted**: archiving a node or destroying a linked instance transitions `nodes.status = 'archived'` while preserving the row for audit integrity.

---

## 2. Final 6-Table PostgreSQL 16 Schema

All 5 mutable tables (`users`, `nodes`, `relay_endpoints`, `instances`, `policy_rules`) inherit `BaseModel`:
`id (uuid PK, UUIDv7)`, `created_at (timestamptz)`, `updated_at (timestamptz)`, `created_by (uuid NULL)`, `updated_by (uuid NULL)`, `extra (jsonb NOT NULL DEFAULT '{}')`.
The append-only partitioned audit table `connection_records` intentionally omits `updated_at`/`created_by`/`updated_by`/`extra` and has zero foreign keys.

| # | Table | Key Columns & Constraints | Purpose |
|---|---|---|---|
| 1 | `users` | `auth_provider` (default `'local'`), `auth_subject`, `UNIQUE(auth_provider, auth_subject)`, `username` (partial unique `WHERE username IS NOT NULL AND username <> ''`), `password_hash` (`CHECK (auth_provider = 'local' OR password_hash IS NULL)`), `platform_role` (`admin\|member`), `display_name`, `status` (`active\|disabled`) | Standalone local accounts + external OIDC/JWT shadow users |
| 2 | `nodes` | `device_net_id` (`UNIQUE`, strictly validated against `derive(public_key)`), `public_key` (`bytea`, 32-byte Ed25519 `CHECK octet_length=32`), `owner_id`, `display_name`, `capabilities` (`jsonb`), `status` (`active\|archived`) | Pure cryptographic mesh node registry; never hard-deleted |
| 3 | `relay_endpoints` | `name`, `kind` (`stun\|turn\|relay`), `endpoint` (`UNIQUE`), `region`, `auth_config` (`bytea`, AES-256-GCM encrypted), `weight` (`>=0`), `enabled` | Dynamically drives `/devicenet/ice_servers` and TURN HMAC-SHA1 credentials |
| 4 | `connection_records` | `PRIMARY KEY (id, started_at) PARTITION BY RANGE (started_at)` + `connection_records_default`; `UNIQUE(connection_id, started_at)`, `src_node_id`, `src_owner_id`, `dst_node_id`, `dst_owner_id`, `capability`, `path_kind` (`p2p\|turn\|relay`), `relay_endpoint`, `rtt_ms`, `status` (`active\|closed\|rejected`), `close_reason`, `ended_at` | Append-only partitioned connection audit log with zero FK lock contention |
| 5 | `instances` | `owner_id`, `node_id` (`uuid NULL`, partial unique `WHERE node_id IS NOT NULL`, **zero DB FK**), `provider` (`sandbox_slot\|k8s_container\|cloud_vm`), `provider_ref`, `desired_state` (`running\|stopped`), `phase` (`pending\|running\|suspended\|stopped\|error`), `lease_epoch` (monotonic CAS), `spec` (`jsonb`: `limits`, `mounts`, `idle_suspend_seconds`) | Fixed-container DSH instances; node registration carrying `instance_id` auto-backfills `instances.node_id` for `WakeHook` sub-second waking |
| 6 | `policy_rules` | `source` (`admin\|external\|owner`), `domain` (open string), `subject_type` (`user\|any`), `subject_id`, `resource_type` (`node\|instance\|*`), `resource_id`, `action` (open string), `effect` (`allow\|deny`), `conditions` (`jsonb`), `expires_at`, `UNIQUE(source, domain, subject_type, subject_id, resource_type, resource_id, action)` | Source-prioritized, dynamically extensible ACL rules |

---

## 3. Extensible Policy Center & Four Decision Invariants

- **Source Precedence**: `admin (100) > external (50) > owner (10)`. A lower-priority source cannot modify or delete a rule authored by a higher-priority source.
- **Four Decision Invariants**:
  1. Filter non-expired rules (`expires_at IS NULL OR expires_at > now`) matching `domain`, `subject`, `resource`, and `action` (exact match, `*`, or prefix wildcard such as `route:terminal/*`).
  2. **Deny always overrides**: any matching `deny` rule rejects the request and returns `extra.reason` from the highest-priority deny source.
  3. If no `deny` rule matches and `owner_id == uid`, the resource owner is allowed by default.
  4. Non-owners default to deny; when one or more `allow` rules match, `conditions` (`paths`, `readonly`, `session_id`) are reduced to their **strictest intersection** (an empty intersection fails closed).
- **Dynamic Policy Capability Registry**:
  - Pre-registers built-in domains: `mesh` (`connect`, `signal`, `relay`, `*`), `compute` (`wake`, `lifecycle`, `proxy`, `*`), and `dsh` (`route:api/session/*`, `route:terminal/*`, `route:sidebar/files/read`, `route:sidebar/files/write`, `route:sidebar/git`, `*`).
  - Exposes `GET/POST /v1/policy/capabilities` so new plugins or application domains can register capability dictionaries at runtime.
  - Exposes `POST /v1/policy/ticket` to evaluate effective domain rules for a target node and sign a short-lived Ed25519 JWT ticket for offline enforcement by remote DSH Gatekeeper PEPs.

---

## 4. Clean 7-Group Business REST API (Gin)

Full OpenAPI 3.1 contract: [`api/openapi/control-v1.yaml`](../../api/openapi/control-v1.yaml) (verified in CI against live `gin.Engine.Routes()`):

1. **Auth**: `GET /v1/auth/setup-status`, `POST /v1/auth/setup`, `POST /v1/auth/login`, `GET /v1/auth/me`, `PUT /v1/auth/password`
2. **Users**: `GET|POST /v1/users`, `GET|PATCH /v1/users/:id`, `POST /v1/users/:id/reset-password`, `PUT /v1/users/external`
3. **Nodes & DeviceNet**: `GET /v1/nodes`, `GET|PATCH /v1/nodes/:id`, `POST /v1/nodes/:id/archive`, `POST /v1/pair/{start,exchange}`, `GET /v1/signal/ws`, `/v1/mesh/devicenet/{challenge,register,endpoints,ready,token,ice_servers,signal,close,devices,audit/report}` (plus optional `/client` compat mount)
4. **Relays**: `GET|POST /v1/relays`, `PATCH|DELETE /v1/relays/:id`
5. **Connections**: `GET /v1/connections`, `POST /v1/connections/report`
6. **Instances & Hosts**: `GET|POST /v1/instances`, `GET|DELETE /v1/instances/:id`, `POST /v1/instances/:id/{start,suspend,stop}`, `ANY /v1/instances/:id/proxy/*path`, `GET /v1/hosts`, `POST /v1/hosts/{register,heartbeat}`
7. **Policies**: `GET|POST /v1/policies`, `DELETE /v1/policies/:id`, `GET|POST /v1/policy/capabilities`, `POST /v1/policy/ticket`
