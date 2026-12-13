BEGIN;

-- Serialize concurrent schema initialization across replicas and migration jobs.
SELECT pg_advisory_xact_lock(734928105421);

CREATE TABLE IF NOT EXISTS schema_migrations (
    version TEXT PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS batches (
    id TEXT PRIMARY KEY,
    namespace TEXT NOT NULL,
    status TEXT NOT NULL,
    producer_type TEXT NOT NULL,
    producer_id TEXT NOT NULL,
    producer_issuer TEXT NOT NULL DEFAULT '',
    upload_channel TEXT NOT NULL,
    source_device_type TEXT NOT NULL DEFAULT '',
    source_device_id TEXT NOT NULL DEFAULT '',
    source_reference TEXT NOT NULL DEFAULT '',
    source_collected_at TIMESTAMPTZ,
    total_bytes BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    completed_at TIMESTAMPTZ,
    deleted_actor_type TEXT,
    deleted_actor_id TEXT,
    deleted_actor_issuer TEXT,
    deleted_reason TEXT,
    deleted_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_batches_created_id
    ON batches (created_at DESC, id DESC)
    WHERE status <> 'DELETED';
CREATE INDEX IF NOT EXISTS idx_batches_namespace_created
    ON batches (namespace, created_at DESC, id DESC)
    WHERE status <> 'DELETED';
CREATE INDEX IF NOT EXISTS idx_batches_producer_created
    ON batches (producer_id, created_at DESC, id DESC)
    WHERE status <> 'DELETED';
CREATE INDEX IF NOT EXISTS idx_batches_device_created
    ON batches (source_device_id, created_at DESC, id DESC)
    WHERE status <> 'DELETED' AND source_device_id <> '';
CREATE INDEX IF NOT EXISTS idx_batches_status
    ON batches (status);

CREATE TABLE IF NOT EXISTS files (
    id TEXT PRIMARY KEY,
    batch_id TEXT NOT NULL REFERENCES batches(id) ON DELETE CASCADE,
    batch_order INT NOT NULL DEFAULT 0,
    upload_id TEXT NOT NULL UNIQUE,
    item_key TEXT NOT NULL,
    role TEXT NOT NULL,
    group_key TEXT NOT NULL DEFAULT '',
    related_item_key TEXT NOT NULL DEFAULT '',
    sequence_no INT,
    segment_start_ms BIGINT,
    segment_end_ms BIGINT,
    original_name TEXT NOT NULL,
    mime_type TEXT NOT NULL,
    size_bytes BIGINT NOT NULL,
    expected_checksum_algo TEXT NOT NULL,
    expected_checksum_value TEXT NOT NULL,
    sha256 TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL,
    received_bytes BIGINT NOT NULL DEFAULT 0,
    is_packed BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    transfer_completed_at TIMESTAMPTZ,
    failure TEXT NOT NULL DEFAULT '',
    deleted_actor_type TEXT,
    deleted_actor_id TEXT,
    deleted_actor_issuer TEXT,
    deleted_reason TEXT,
    deleted_at TIMESTAMPTZ,
    physical_deleted_at TIMESTAMPTZ,
    UNIQUE (batch_id, item_key)
);

CREATE INDEX IF NOT EXISTS idx_files_batch_order
    ON files (batch_id, batch_order ASC);
CREATE INDEX IF NOT EXISTS idx_files_created_id
    ON files (created_at DESC, id DESC)
    WHERE status <> 'DELETED';
CREATE INDEX IF NOT EXISTS idx_files_status
    ON files (status);
CREATE INDEX IF NOT EXISTS idx_files_pending_cleanup
    ON files (deleted_at)
    WHERE status = 'DELETED' AND physical_deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_files_completed_unbound
    ON files (transfer_completed_at)
    WHERE status = 'COMPLETED';

CREATE TABLE IF NOT EXISTS uploads (
    id TEXT PRIMARY KEY,
    file_id TEXT NOT NULL UNIQUE REFERENCES files(id) ON DELETE CASCADE,
    status TEXT NOT NULL,
    is_packed BOOLEAN NOT NULL DEFAULT FALSE,
    chunk_size_bytes BIGINT NOT NULL,
    chunk_count INT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    idle_expires_at TIMESTAMPTZ NOT NULL,
    absolute_expires_at TIMESTAMPTZ NOT NULL,
    failure TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_uploads_open_expiry
    ON uploads (idle_expires_at, absolute_expires_at)
    WHERE status = 'OPEN';
CREATE INDEX IF NOT EXISTS idx_uploads_verifying
    ON uploads (updated_at)
    WHERE status = 'VERIFYING';

CREATE TABLE IF NOT EXISTS packed_parts (
    upload_id TEXT NOT NULL REFERENCES uploads(id) ON DELETE CASCADE,
    chunk_index INT NOT NULL,
    size_bytes BIGINT NOT NULL,
    sha256 TEXT NOT NULL,
    received_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (upload_id, chunk_index)
);

CREATE TABLE IF NOT EXISTS credentials (
    token_hash TEXT PRIMARY KEY,
    kind TEXT NOT NULL,
    target_id TEXT NOT NULL,
    subject_type TEXT NOT NULL,
    subject_id TEXT NOT NULL,
    subject_issuer TEXT NOT NULL DEFAULT '',
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_credentials_target
    ON credentials (target_id);
CREATE INDEX IF NOT EXISTS idx_credentials_expires_at
    ON credentials (expires_at);

CREATE TABLE IF NOT EXISTS retentions (
    id TEXT PRIMARY KEY,
    file_id TEXT NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    holder_type TEXT NOT NULL,
    holder_id TEXT NOT NULL,
    holder_issuer TEXT NOT NULL DEFAULT '',
    holder_label TEXT NOT NULL DEFAULT '',
    permanent BOOLEAN NOT NULL DEFAULT FALSE,
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT chk_retentions_expiry CHECK (permanent = TRUE OR expires_at IS NOT NULL)
);

CREATE INDEX IF NOT EXISTS idx_retentions_file_id
    ON retentions (file_id);
CREATE INDEX IF NOT EXISTS idx_retentions_expires_at
    ON retentions (expires_at)
    WHERE permanent = FALSE;

CREATE TABLE IF NOT EXISTS idempotency (
    id TEXT PRIMARY KEY,
    request_hash TEXT NOT NULL,
    batch_id TEXT NOT NULL REFERENCES batches(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_idempotency_expires_at
    ON idempotency (expires_at);
CREATE INDEX IF NOT EXISTS idx_idempotency_batch_id
    ON idempotency (batch_id);

INSERT INTO schema_migrations (version)
VALUES ('001_init')
ON CONFLICT (version) DO NOTHING;

COMMIT;
