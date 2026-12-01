-- +goose Up
CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE admin_users (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username      TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE tenants (
    id                        UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name                      TEXT NOT NULL UNIQUE,
    total_quota_tokens        BIGINT CHECK (total_quota_tokens IS NULL OR total_quota_tokens >= 0),
    used_quota_tokens         BIGINT NOT NULL DEFAULT 0 CHECK (used_quota_tokens >= 0),
    tpm_limit                 BIGINT NOT NULL CHECK (tpm_limit >= 0),
    max_single_request_tokens INT NOT NULL CHECK (max_single_request_tokens > 0),
    status                    TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    created_at                TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at                TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE virtual_keys (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      UUID NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
    name           TEXT NOT NULL,
    key_prefix     TEXT NOT NULL,
    key_hash       BYTEA NOT NULL UNIQUE CHECK (octet_length(key_hash) = 32),
    allowed_models JSONB NOT NULL DEFAULT '[]'::jsonb,
    rpm_limit      INT NOT NULL DEFAULT 0 CHECK (rpm_limit >= 0),
    status         TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled', 'revoked')),
    expires_at     TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE models (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name       TEXT NOT NULL UNIQUE,
    enabled    BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE channels (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name              TEXT NOT NULL UNIQUE,
    base_url          TEXT NOT NULL,
    protocol_mode     TEXT NOT NULL CHECK (protocol_mode IN ('chat_completions_only', 'responses_only', 'dual')),
    encrypted_api_key BYTEA NOT NULL,
    api_key_nonce     BYTEA NOT NULL CHECK (octet_length(api_key_nonce) = 12),
    api_key_mask      TEXT NOT NULL,
    enabled           BOOLEAN NOT NULL DEFAULT true,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE routes (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    model_id       UUID NOT NULL REFERENCES models(id) ON DELETE CASCADE,
    channel_id     UUID NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    priority       INT NOT NULL DEFAULT 0 CHECK (priority >= 0),
    weight         INT NOT NULL DEFAULT 100 CHECK (weight > 0),
    upstream_model TEXT NOT NULL DEFAULT '',
    enabled        BOOLEAN NOT NULL DEFAULT true,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (model_id, channel_id)
);

CREATE TABLE ledger_entries (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    request_id      TEXT NOT NULL UNIQUE,
    tenant_id       UUID NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
    virtual_key_id  UUID NOT NULL REFERENCES virtual_keys(id) ON DELETE RESTRICT,
    model_id        UUID REFERENCES models(id) ON DELETE RESTRICT,
    channel_id      UUID REFERENCES channels(id) ON DELETE RESTRICT,
    endpoint        TEXT NOT NULL,
    upstream_model  TEXT NOT NULL DEFAULT '',
    stream          BOOLEAN NOT NULL DEFAULT false,
    input_tokens    INT NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
    output_tokens   INT NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
    total_tokens    INT NOT NULL DEFAULT 0 CHECK (total_tokens >= 0),
    usage_estimated BOOLEAN NOT NULL DEFAULT false,
    http_status     INT NOT NULL,
    ttft_ms         INT NOT NULL DEFAULT 0 CHECK (ttft_ms >= 0),
    duration_ms     INT NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
    error_code      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_virtual_keys_tenant_id ON virtual_keys (tenant_id);
CREATE INDEX idx_routes_model_id ON routes (model_id, priority, enabled);
CREATE INDEX idx_ledger_entries_tenant_created ON ledger_entries (tenant_id, created_at DESC);
CREATE INDEX idx_ledger_entries_vkey_created ON ledger_entries (virtual_key_id, created_at DESC);
CREATE INDEX idx_ledger_entries_created ON ledger_entries (created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS ledger_entries;
DROP TABLE IF EXISTS routes;
DROP TABLE IF EXISTS channels;
DROP TABLE IF EXISTS models;
DROP TABLE IF EXISTS virtual_keys;
DROP TABLE IF EXISTS tenants;
DROP TABLE IF EXISTS admin_users;
