-- Run once against the Skiff database before replacing the v0.1 binaries.
BEGIN;
SELECT pg_advisory_xact_lock(4075139);
DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM schema_migrations WHERE version='001_initial.sql' AND checksum IN ('423cb3db250233017e3d22adfed35dc21a47358bdae86ed4ee78479651f03d9f','cd7dc229d961e5b0b8470f3332eff8bcfcf088de4e0bafc607bb205a76663640')) THEN
        RAISE EXCEPTION 'unexpected v0.1 baseline checksum';
    END IF;
END $$;
ALTER TABLE users ALTER COLUMN cloud_storage_quota_bytes DROP DEFAULT,
                  ALTER COLUMN cloud_storage_quota_bytes DROP NOT NULL;
CREATE TABLE IF NOT EXISTS cloud_storage_reports (
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    source text NOT NULL CHECK (source IN ('bot','worker')),
    revision bigint NOT NULL CHECK (revision > 0),
    file_bytes bigint NOT NULL CHECK (file_bytes >= 0),
    PRIMARY KEY (user_id, source)
);
UPDATE schema_migrations SET checksum='cd7dc229d961e5b0b8470f3332eff8bcfcf088de4e0bafc607bb205a76663640' WHERE version='001_initial.sql' AND checksum='423cb3db250233017e3d22adfed35dc21a47358bdae86ed4ee78479651f03d9f';
COMMIT;
