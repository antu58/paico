-- Quiesce Skiff writers; run psql -v ON_ERROR_STOP=1 -f session-engine-switch.sql.
BEGIN;
SELECT pg_advisory_xact_lock(4075139);
DO $upgrade$
DECLARE baseline text;
BEGIN
    SELECT checksum INTO STRICT baseline FROM schema_migrations WHERE version='001_initial.sql' FOR UPDATE;
    IF baseline='8d9a919461ffa0629a268ace643afe026f6913c9c1aa07ed6462e47a19468f86' THEN RETURN; END IF;
    IF baseline<>'f1eab7d15bb4c54c2857ce5c519130fd34f267219b8d7d4d76e4e5a3dc4d89fa' THEN
        RAISE EXCEPTION 'unexpected session engine baseline checksum %', baseline;
    END IF;
    -- Native model turns retain the engine and directory generation admitted with
    -- their lease, even when the conversation changes its next-turn configuration.
    ALTER TABLE bot_sessions
        ADD COLUMN engine_generation integer NOT NULL DEFAULT 0 CHECK (engine_generation >= 0),
        ADD COLUMN engine_handoff jsonb,
        ADD COLUMN active_turn_engine text,
        ADD COLUMN active_turn_generation integer;
    ALTER TABLE session_messages
        ADD COLUMN engine_switch jsonb,
        DROP CONSTRAINT session_messages_role_check,
        ADD CONSTRAINT session_messages_role_check CHECK (role IN ('user','assistant','system')),
        ADD CONSTRAINT session_messages_engine_switch_check CHECK (
            (role = 'system' AND engine_switch IS NOT NULL AND status = 'sent' AND NOT interrupted AND turn_id IS NULL AND reply_to_message_id IS NULL)
            OR (role <> 'system' AND engine_switch IS NULL));

    -- Materialize the effective settings used by legacy same-engine sessions.
    UPDATE bot_sessions s SET chat_model=b.chat_model,chat_thinking=b.chat_thinking
        FROM bots b WHERE (s.user_id,s.bot_id)=(b.user_id,b.id)
        AND s.chat_engine=b.chat_engine AND (s.chat_model,s.chat_thinking) IS DISTINCT FROM (b.chat_model,b.chat_thinking);
    UPDATE bot_sessions SET active_turn_engine=coalesce(chat_engine,'pi'),active_turn_generation=0
        WHERE active_turn_id IS NOT NULL;

CREATE FUNCTION snapshot_chat_turn_engine() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' OR NEW.active_turn_id IS DISTINCT FROM OLD.active_turn_id THEN
        IF NEW.active_turn_id IS NULL THEN
            NEW.active_turn_engine := NULL;
            NEW.active_turn_generation := NULL;
        ELSE
            NEW.active_turn_engine := coalesce(NEW.chat_engine, 'pi');
            NEW.active_turn_generation := NEW.engine_generation;
            IF NEW.engine_handoff IS NOT NULL THEN
                NEW.engine_handoff := NEW.engine_handoff || '{"started":true}'::jsonb;
            END IF;
        END IF;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER snapshot_chat_turn_engine BEFORE INSERT OR UPDATE OF active_turn_id ON bot_sessions
    FOR EACH ROW EXECUTE FUNCTION snapshot_chat_turn_engine();

    UPDATE schema_migrations SET checksum='8d9a919461ffa0629a268ace643afe026f6913c9c1aa07ed6462e47a19468f86' WHERE version='001_initial.sql';
END $upgrade$;
COMMIT;
