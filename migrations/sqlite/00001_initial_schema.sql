-- +goose Up
-- +goose StatementBegin

-- 1. users (SQLite-compatible parity schema for unit tests & standalone dev)
CREATE TABLE users (
    id            TEXT     PRIMARY KEY,
    created_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    created_by    TEXT     NULL,
    updated_by    TEXT     NULL,
    extra         TEXT     NOT NULL DEFAULT '{}',
    auth_provider TEXT     NOT NULL DEFAULT 'local',
    auth_subject  TEXT     NOT NULL,
    username      TEXT     NULL,
    password_hash TEXT     NULL,
    platform_role TEXT     NOT NULL DEFAULT 'member' CHECK (platform_role IN ('admin', 'member')),
    display_name  TEXT     NOT NULL DEFAULT '',
    status        TEXT     NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    UNIQUE (auth_provider, auth_subject),
    CHECK (auth_provider = 'local' OR password_hash IS NULL)
);

CREATE UNIQUE INDEX idx_users_username_unique
    ON users (username)
    WHERE username IS NOT NULL AND username <> '';

-- 2. nodes
CREATE TABLE nodes (
    id            TEXT     PRIMARY KEY,
    created_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    created_by    TEXT     NULL,
    updated_by    TEXT     NULL,
    extra         TEXT     NOT NULL DEFAULT '{}',
    device_net_id TEXT     NOT NULL UNIQUE,
    public_key    BLOB     NOT NULL CHECK (length(public_key) = 32),
    owner_id      TEXT     NOT NULL,
    display_name  TEXT     NOT NULL DEFAULT '',
    capabilities  TEXT     NOT NULL DEFAULT '[]',
    status        TEXT     NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived'))
);

CREATE INDEX idx_nodes_owner_status ON nodes (owner_id, status);

-- 3. relay_endpoints
CREATE TABLE relay_endpoints (
    id          TEXT     PRIMARY KEY,
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    created_by  TEXT     NULL,
    updated_by  TEXT     NULL,
    extra       TEXT     NOT NULL DEFAULT '{}',
    name        TEXT     NOT NULL,
    kind        TEXT     NOT NULL CHECK (kind IN ('stun', 'turn', 'relay')),
    endpoint    TEXT     NOT NULL UNIQUE,
    region      TEXT     NOT NULL DEFAULT 'default',
    auth_config BLOB     NULL,
    weight      INTEGER  NOT NULL DEFAULT 100 CHECK (weight >= 0),
    enabled     INTEGER  NOT NULL DEFAULT 1
);

CREATE INDEX idx_relay_endpoints_enabled_kind ON relay_endpoints (enabled, kind, weight DESC);

-- 4. connection_records
CREATE TABLE connection_records (
    id             TEXT     NOT NULL,
    started_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    connection_id  TEXT     NOT NULL,
    src_node_id    TEXT     NOT NULL,
    src_owner_id   TEXT     NOT NULL,
    dst_node_id    TEXT     NOT NULL,
    dst_owner_id   TEXT     NOT NULL,
    capability     TEXT     NOT NULL DEFAULT '',
    path_kind      TEXT     NOT NULL CHECK (path_kind IN ('p2p', 'turn', 'relay')),
    relay_endpoint TEXT     NOT NULL DEFAULT '',
    rtt_ms         INTEGER  NULL,
    status         TEXT     NOT NULL CHECK (status IN ('active', 'closed', 'rejected')),
    close_reason   TEXT     NOT NULL DEFAULT '',
    ended_at       DATETIME NULL,
    PRIMARY KEY (id, started_at),
    UNIQUE (connection_id, started_at)
);

CREATE INDEX idx_conn_records_src_started    ON connection_records (src_node_id, started_at DESC);
CREATE INDEX idx_conn_records_dst_started    ON connection_records (dst_node_id, started_at DESC);
CREATE INDEX idx_conn_records_status_started ON connection_records (status, started_at DESC);

-- 5. instances (ZERO foreign key to nodes)
CREATE TABLE instances (
    id            TEXT     PRIMARY KEY,
    created_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    created_by    TEXT     NULL,
    updated_by    TEXT     NULL,
    extra         TEXT     NOT NULL DEFAULT '{}',
    owner_id      TEXT     NOT NULL,
    node_id       TEXT     NULL,
    provider      TEXT     NOT NULL DEFAULT 'sandbox_slot' CHECK (provider IN ('sandbox_slot', 'k8s_container', 'cloud_vm')),
    provider_ref  TEXT     NOT NULL DEFAULT '',
    desired_state TEXT     NOT NULL DEFAULT 'running' CHECK (desired_state IN ('running', 'stopped')),
    phase         TEXT     NOT NULL DEFAULT 'pending' CHECK (phase IN ('pending', 'running', 'suspended', 'stopped', 'error')),
    lease_epoch   INTEGER  NOT NULL DEFAULT 1,
    spec          TEXT     NOT NULL DEFAULT '{}'
);

CREATE UNIQUE INDEX idx_instances_node_id_unique
    ON instances (node_id)
    WHERE node_id IS NOT NULL;

CREATE INDEX idx_instances_owner_phase ON instances (owner_id, phase);

-- 6. policy_rules
CREATE TABLE policy_rules (
    id            TEXT     PRIMARY KEY,
    created_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    created_by    TEXT     NULL,
    updated_by    TEXT     NULL,
    extra         TEXT     NOT NULL DEFAULT '{}',
    source        TEXT     NOT NULL CHECK (source IN ('admin', 'external', 'owner')),
    domain        TEXT     NOT NULL,
    subject_type  TEXT     NOT NULL CHECK (subject_type IN ('user', 'any')),
    subject_id    TEXT     NOT NULL,
    resource_type TEXT     NOT NULL,
    resource_id   TEXT     NOT NULL,
    action        TEXT     NOT NULL,
    effect        TEXT     NOT NULL CHECK (effect IN ('allow', 'deny')),
    conditions    TEXT     NOT NULL DEFAULT '{}',
    expires_at    DATETIME NULL,
    UNIQUE (source, domain, subject_type, subject_id, resource_type, resource_id, action)
);

CREATE INDEX idx_policy_rules_lookup
    ON policy_rules (domain, resource_type, resource_id, subject_type, subject_id);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS policy_rules;
DROP TABLE IF EXISTS instances;
DROP TABLE IF EXISTS connection_records;
DROP TABLE IF EXISTS relay_endpoints;
DROP TABLE IF EXISTS nodes;
DROP TABLE IF EXISTS users;
-- +goose StatementEnd
