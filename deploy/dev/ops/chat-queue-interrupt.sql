-- Run using psql -v ON_ERROR_STOP=1 after quiescing all Skiff writers.
-- The checksum gate and advisory lock match skiff-server migrate.
BEGIN;
SELECT pg_advisory_xact_lock(4075139);
DO $upgrade$
DECLARE baseline text;
BEGIN
    SELECT checksum INTO STRICT baseline FROM schema_migrations WHERE version='001_initial.sql' FOR UPDATE;
    IF baseline='6773319b443c84f96ecbdf565b6226dca4ebd1f1baa895f4e81bda9c139f71da' THEN RETURN; END IF;
    IF baseline<>'c617084b421683a6fb198ba1676ce65d28d74435ef2f2adba8032edc1d1beefa' THEN
        RAISE EXCEPTION 'unexpected chat queue baseline checksum %', baseline;
    END IF;

    ALTER TABLE session_messages
        ADD COLUMN interrupted boolean DEFAULT false NOT NULL,
        ADD COLUMN queue_input jsonb DEFAULT '{}'::jsonb NOT NULL,
        DROP CONSTRAINT session_messages_status_check,
        ADD CONSTRAINT session_messages_status_check CHECK (status IN ('sending','failed','sent','queued')),
        ADD CONSTRAINT session_messages_interrupted_role_check CHECK (NOT interrupted OR role = 'assistant'),
        ADD CONSTRAINT session_messages_queue_check CHECK (status <> 'queued' OR (role = 'user' AND turn_id IS NULL));
    CREATE INDEX session_messages_queue_fifo ON session_messages (session_id, created_at, id) WHERE status = 'queued';

    UPDATE schema_migrations SET checksum='6773319b443c84f96ecbdf565b6226dca4ebd1f1baa895f4e81bda9c139f71da' WHERE version='001_initial.sql';
END $upgrade$;
COMMIT;
