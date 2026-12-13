BEGIN;

-- Serialize schema migrations across concurrent startup replicas.
SELECT pg_advisory_xact_lock(734928106311);

CREATE TABLE IF NOT EXISTS push_apps (
    app_id             TEXT PRIMARY KEY,
    name               TEXT        NOT NULL,
    enabled            BOOLEAN     NOT NULL DEFAULT TRUE,
    service_key_hash   TEXT        NOT NULL DEFAULT '',
    service_key_prefix TEXT        NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS push_app_channels (
    app_id                TEXT        NOT NULL REFERENCES push_apps(app_id) ON DELETE CASCADE,
    channel               TEXT        NOT NULL,
    enabled               BOOLEAN     NOT NULL DEFAULT FALSE,
    environment           TEXT        NOT NULL DEFAULT 'production',
    public_config_json    JSONB       NOT NULL DEFAULT '{}'::jsonb,
    encrypted_credentials TEXT        NOT NULL DEFAULT '',
    credentials_configured BOOLEAN    NOT NULL DEFAULT FALSE,
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (app_id, channel)
);

CREATE TABLE IF NOT EXISTS push_templates (
    app_id               TEXT        NOT NULL REFERENCES push_apps(app_id) ON DELETE CASCADE,
    template_code        TEXT        NOT NULL,
    channel              TEXT        NOT NULL,
    external_template_id TEXT        NOT NULL DEFAULT '',
    channel_id           TEXT        NOT NULL DEFAULT '',
    description          TEXT        NOT NULL DEFAULT '',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (app_id, template_code, channel)
);

CREATE TABLE IF NOT EXISTS push_devices (
    app_id         TEXT        NOT NULL REFERENCES push_apps(app_id) ON DELETE CASCADE,
    device_id      TEXT        NOT NULL,
    channel        TEXT        NOT NULL,
    user_id        TEXT        NOT NULL,
    platform       TEXT        NOT NULL,
    vendor         TEXT        NOT NULL DEFAULT 'other',
    push_token     TEXT        NOT NULL DEFAULT '',
    sandbox        BOOLEAN     NOT NULL DEFAULT FALSE,
    app_version    TEXT        NOT NULL DEFAULT '',
    locale         TEXT        NOT NULL DEFAULT '',
    active         BOOLEAN     NOT NULL DEFAULT TRUE,
    last_seen_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    invalid_reason TEXT        NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (app_id, device_id, channel)
);

CREATE INDEX IF NOT EXISTS idx_push_devices_app_user_active
    ON push_devices (app_id, user_id, active);

CREATE INDEX IF NOT EXISTS idx_push_devices_app_user_platform_seen
    ON push_devices (app_id, user_id, platform, last_seen_at DESC)
    WHERE active = TRUE;

CREATE TABLE IF NOT EXISTS push_messages (
    message_id                  TEXT        PRIMARY KEY,
    app_id                      TEXT        NOT NULL REFERENCES push_apps(app_id) ON DELETE CASCADE,
    idempotency_key             TEXT        NOT NULL DEFAULT '',
    request_hash                TEXT        NOT NULL DEFAULT '',
    target_user_ids             TEXT[]      NOT NULL DEFAULT '{}',
    target_device_ids           TEXT[]      NOT NULL DEFAULT '{}',
    title                       TEXT        NOT NULL DEFAULT '',
    subtitle                    TEXT        NOT NULL DEFAULT '',
    body                        TEXT        NOT NULL DEFAULT '',
    template_code               TEXT        NOT NULL DEFAULT '',
    template_vars_json          JSONB       NOT NULL DEFAULT '{}'::jsonb,
    deep_link                   TEXT        NOT NULL DEFAULT '',
    data_json                   JSONB       NOT NULL DEFAULT '{}'::jsonb,
    collapse_key                TEXT        NOT NULL DEFAULT '',
    badge                       INTEGER,
    silent                      BOOLEAN     NOT NULL DEFAULT FALSE,
    priority                    TEXT        NOT NULL DEFAULT 'normal',
    ttl_seconds                 INTEGER     NOT NULL DEFAULT 86400,
    expires_at                  TIMESTAMPTZ NOT NULL,
    suppress_if_active_platforms TEXT[]     NOT NULL DEFAULT '{}',
    suppress_window_seconds     INTEGER     NOT NULL DEFAULT 30,
    created_by                  TEXT        NOT NULL DEFAULT '',
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_push_messages_app_idempotency
    ON push_messages (app_id, idempotency_key)
    WHERE idempotency_key <> '';

CREATE INDEX IF NOT EXISTS idx_push_messages_app_created
    ON push_messages (app_id, created_at DESC);

CREATE TABLE IF NOT EXISTS push_deliveries (
    delivery_id         TEXT        PRIMARY KEY,
    message_id          TEXT        NOT NULL REFERENCES push_messages(message_id) ON DELETE CASCADE,
    app_id              TEXT        NOT NULL REFERENCES push_apps(app_id) ON DELETE CASCADE,
    user_id             TEXT        NOT NULL,
    device_id           TEXT        NOT NULL,
    platform            TEXT        NOT NULL,
    vendor              TEXT        NOT NULL,
    channel             TEXT        NOT NULL,
    push_token          TEXT        NOT NULL DEFAULT '',
    sandbox             BOOLEAN     NOT NULL DEFAULT FALSE,
    status              TEXT        NOT NULL,
    attempt             INTEGER     NOT NULL DEFAULT 0,
    max_attempts        INTEGER     NOT NULL DEFAULT 5,
    next_retry_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    provider_message_id TEXT        NOT NULL DEFAULT '',
    error_code          TEXT        NOT NULL DEFAULT '',
    error_summary       TEXT        NOT NULL DEFAULT '',
    suppressed_reason   TEXT        NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    sent_at             TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_push_deliveries_claim
    ON push_deliveries (next_retry_at ASC, created_at ASC)
    WHERE status = 'queued';

CREATE INDEX IF NOT EXISTS idx_push_deliveries_message
    ON push_deliveries (message_id, created_at ASC);

CREATE INDEX IF NOT EXISTS idx_push_deliveries_app_created
    ON push_deliveries (app_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_push_deliveries_status_created
    ON push_deliveries (status, created_at DESC);

COMMIT;
