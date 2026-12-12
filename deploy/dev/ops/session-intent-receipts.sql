-- Run as the business table owner after stopping writers and verifying the backup.
BEGIN;
SELECT pg_advisory_xact_lock(4075139);
DO $upgrade$
DECLARE baseline text;
BEGIN
    SELECT checksum INTO STRICT baseline FROM schema_migrations WHERE version='001_initial.sql' FOR UPDATE;
    IF EXISTS (SELECT 1 FROM schema_migrations WHERE version<>'001_initial.sql') THEN
        RAISE EXCEPTION 'unexpected migration history for the single-baseline upgrade';
    END IF;
    IF baseline='0c5f87e847d5f9d843f65ffd86e01603e86ecc0ae244ee80a2719817588e981e' THEN RETURN; END IF;
    IF baseline<>'3b8620c59cfabde0c7415995888271e505b0d7a356d9e759bbe55c4186799659' THEN
        RAISE EXCEPTION 'unexpected baseline checksum %', baseline;
    END IF;

    ALTER TABLE platform_cloud_agents DROP CONSTRAINT platform_cloud_agents_engine_check;
    ALTER TABLE platform_cloud_agents ADD CONSTRAINT platform_cloud_agents_engine_check
        CHECK (engine IN ('pi', 'codex', 'claude', 'agy', 'zcode'));
    INSERT INTO platform_cloud_agents(engine, enabled) VALUES ('pi', true)
    ON CONFLICT (engine) DO NOTHING;

    CREATE TABLE session_intent_receipts (
        user_id text NOT NULL,
        bot_id text NOT NULL,
        session_id text,
        scope text NOT NULL,
        intent_key text NOT NULL,
        request_hash text NOT NULL,
        result_id text NOT NULL,
        UNIQUE NULLS NOT DISTINCT(user_id,bot_id,session_id,scope,intent_key),
        FOREIGN KEY(user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE,
        FOREIGN KEY(user_id,bot_id,session_id) REFERENCES bot_sessions(user_id,bot_id,id) ON DELETE CASCADE
    );
    UPDATE schema_migrations SET checksum='0c5f87e847d5f9d843f65ffd86e01603e86ecc0ae244ee80a2719817588e981e' WHERE version='001_initial.sql';
END $upgrade$;
COMMIT;
