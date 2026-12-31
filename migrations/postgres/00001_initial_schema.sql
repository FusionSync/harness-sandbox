-- +goose Up
-- +goose StatementBegin

-- 1. users (BaseModel + standalone local auth & OIDC/external subject mapping)
CREATE TABLE users (
    id            uuid         PRIMARY KEY,
    created_at    timestamptz  NOT NULL DEFAULT now(),
    updated_at    timestamptz  NOT NULL DEFAULT now(),
    created_by    uuid         NULL,
    updated_by    uuid         NULL,
    extra         jsonb        NOT NULL DEFAULT '{}'::jsonb,
    auth_provider varchar(32)  NOT NULL DEFAULT 'local',
    auth_subject  varchar(128) NOT NULL,
    username      varchar(64)  NULL,
    password_hash text         NULL,
    platform_role varchar(16)  NOT NULL DEFAULT 'member' CHECK (platform_role IN ('admin', 'member')),
    display_name  varchar(128) NOT NULL DEFAULT '',
    status        varchar(16)  NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    CONSTRAINT uq_users_provider_subject UNIQUE (auth_provider, auth_subject),
    CONSTRAINT chk_users_local_password  CHECK (auth_provider = 'local' OR password_hash IS NULL)
);

CREATE UNIQUE INDEX idx_users_username_unique
    ON users (username)
    WHERE username IS NOT NULL AND username <> '';

-- 2. nodes (BaseModel; dead/retired nodes are NEVER hard-deleted, only marked archived)
CREATE TABLE nodes (
    id            uuid         PRIMARY KEY,
    created_at    timestamptz  NOT NULL DEFAULT now(),
    updated_at    timestamptz  NOT NULL DEFAULT now(),
    created_by    uuid         NULL,
    updated_by    uuid         NULL,
    extra         jsonb        NOT NULL DEFAULT '{}'::jsonb,
    device_net_id varchar(96)  NOT NULL UNIQUE,
    public_key    bytea        NOT NULL CHECK (octet_length(public_key) = 32),
    owner_id      uuid         NOT NULL,
    display_name  varchar(128) NOT NULL DEFAULT '',
    capabilities  jsonb        NOT NULL DEFAULT '[]'::jsonb,
    status        varchar(16)  NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived'))
);

CREATE INDEX idx_nodes_owner_status ON nodes (owner_id, status);

-- 3. relay_endpoints (BaseModel; STUN/TURN/Circuit-Relay endpoints with encrypted auth_config)
CREATE TABLE relay_endpoints (
    id          uuid         PRIMARY KEY,
    created_at  timestamptz  NOT NULL DEFAULT now(),
    updated_at  timestamptz  NOT NULL DEFAULT now(),
    created_by  uuid         NULL,
    updated_by  uuid         NULL,
    extra       jsonb        NOT NULL DEFAULT '{}'::jsonb,
    name        varchar(128) NOT NULL,
    kind        varchar(16)  NOT NULL CHECK (kind IN ('stun', 'turn', 'relay')),
    endpoint    varchar(255) NOT NULL UNIQUE,
    region      varchar(64)  NOT NULL DEFAULT 'default',
    auth_config bytea        NULL,
    weight      int          NOT NULL DEFAULT 100 CHECK (weight >= 0),
    enabled     boolean      NOT NULL DEFAULT true
);

CREATE INDEX idx_relay_endpoints_enabled_kind ON relay_endpoints (enabled, kind, weight DESC);

-- 4. connection_records (append-only range-partitioned audit fact table, zero foreign keys)
CREATE TABLE connection_records (
    id             uuid         NOT NULL,
    started_at     timestamptz  NOT NULL DEFAULT now(),
    connection_id  varchar(128) NOT NULL,
    src_node_id    uuid         NOT NULL,
    src_owner_id   uuid         NOT NULL,
    dst_node_id    uuid         NOT NULL,
    dst_owner_id   uuid         NOT NULL,
    capability     varchar(64)  NOT NULL DEFAULT '',
    path_kind      varchar(16)  NOT NULL CHECK (path_kind IN ('p2p', 'turn', 'relay')),
    relay_endpoint varchar(255) NOT NULL DEFAULT '',
    rtt_ms         int          NULL,
    status         varchar(16)  NOT NULL CHECK (status IN ('active', 'closed', 'rejected')),
    close_reason   varchar(128) NOT NULL DEFAULT '',
    ended_at       timestamptz  NULL,
    PRIMARY KEY (id, started_at),
    CONSTRAINT uq_connection_records_conn_started UNIQUE (connection_id, started_at)
) PARTITION BY RANGE (started_at);

CREATE TABLE connection_records_default PARTITION OF connection_records DEFAULT;

CREATE INDEX idx_conn_records_src_started    ON connection_records (src_node_id, started_at DESC);
CREATE INDEX idx_conn_records_dst_started    ON connection_records (dst_node_id, started_at DESC);
CREATE INDEX idx_conn_records_status_started ON connection_records (status, started_at DESC);

-- 5. instances (BaseModel; ZERO foreign key to nodes for loose WakeHook coupling)
CREATE TABLE instances (
    id            uuid         PRIMARY KEY,
    created_at    timestamptz  NOT NULL DEFAULT now(),
    updated_at    timestamptz  NOT NULL DEFAULT now(),
    created_by    uuid         NULL,
    updated_by    uuid         NULL,
    extra         jsonb        NOT NULL DEFAULT '{}'::jsonb,
    owner_id      uuid         NOT NULL,
    node_id       uuid         NULL,
    provider      varchar(32)  NOT NULL DEFAULT 'sandbox_slot' CHECK (provider IN ('sandbox_slot', 'k8s_container', 'cloud_vm')),
    provider_ref  varchar(128) NOT NULL DEFAULT '',
    desired_state varchar(16)  NOT NULL DEFAULT 'running' CHECK (desired_state IN ('running', 'stopped')),
    phase         varchar(16)  NOT NULL DEFAULT 'pending' CHECK (phase IN ('pending', 'running', 'suspended', 'stopped', 'error')),
    lease_epoch   bigint       NOT NULL DEFAULT 1,
    spec          jsonb        NOT NULL DEFAULT '{}'::jsonb
);

CREATE UNIQUE INDEX idx_instances_node_id_unique
    ON instances (node_id)
    WHERE node_id IS NOT NULL;

CREATE INDEX idx_instances_owner_phase ON instances (owner_id, phase);

-- 6. policy_rules (BaseModel; source-prioritized extensible ACL, open domain & action strings)
CREATE TABLE policy_rules (
    id            uuid         PRIMARY KEY,
    created_at    timestamptz  NOT NULL DEFAULT now(),
    updated_at    timestamptz  NOT NULL DEFAULT now(),
    created_by    uuid         NULL,
    updated_by    uuid         NULL,
    extra         jsonb        NOT NULL DEFAULT '{}'::jsonb,
    source        varchar(16)  NOT NULL CHECK (source IN ('admin', 'external', 'owner')),
    domain        varchar(64)  NOT NULL,
    subject_type  varchar(16)  NOT NULL CHECK (subject_type IN ('user', 'any')),
    subject_id    varchar(128) NOT NULL,
    resource_type varchar(32)  NOT NULL,
    resource_id   varchar(128) NOT NULL,
    action        varchar(128) NOT NULL,
    effect        varchar(8)   NOT NULL CHECK (effect IN ('allow', 'deny')),
    conditions    jsonb        NOT NULL DEFAULT '{}'::jsonb,
    expires_at    timestamptz  NULL,
    CONSTRAINT uq_policy_rules_7col UNIQUE (source, domain, subject_type, subject_id, resource_type, resource_id, action)
);

CREATE INDEX idx_policy_rules_lookup
    ON policy_rules (domain, resource_type, resource_id, subject_type, subject_id);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS policy_rules;
DROP TABLE IF EXISTS instances;
DROP TABLE IF EXISTS connection_records_default;
DROP TABLE IF EXISTS connection_records;
DROP TABLE IF EXISTS relay_endpoints;
DROP TABLE IF EXISTS nodes;
DROP TABLE IF EXISTS users;
-- +goose StatementEnd
