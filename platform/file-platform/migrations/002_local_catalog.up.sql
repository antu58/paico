BEGIN;
SELECT pg_advisory_xact_lock(734928105421);
CREATE TABLE IF NOT EXISTS file_local_catalog_import (
    singleton BOOLEAN PRIMARY KEY CHECK (singleton),
    database_id UUID NOT NULL DEFAULT gen_random_uuid(),
    source_sha256 TEXT,
    imported_at TIMESTAMPTZ
);
INSERT INTO file_local_catalog_import (singleton) VALUES (true) ON CONFLICT DO NOTHING;
INSERT INTO schema_migrations (version) VALUES ('002_local_catalog') ON CONFLICT DO NOTHING;
COMMIT;
