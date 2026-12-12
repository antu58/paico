-- Stop the phase-one writers before applying to the Skiff database.
BEGIN;
SELECT pg_advisory_xact_lock(4075139);
DO $stage2$
DECLARE baseline text;
BEGIN
    SELECT checksum INTO STRICT baseline FROM schema_migrations WHERE version='001_initial.sql' FOR UPDATE;
    IF baseline='2fdbeb92c26d2d31e1c2b94718dc1826b39f875d2a274317e74f0277263d06cd' THEN RETURN; END IF;
    IF baseline<>'cd7dc229d961e5b0b8470f3332eff8bcfcf088de4e0bafc607bb205a76663640' THEN
        RAISE EXCEPTION 'unexpected phase-one checksum %', baseline;
    END IF;
    ALTER TABLE bots ADD COLUMN chat_engine text NOT NULL DEFAULT 'pi' CHECK (chat_engine IN ('pi','codex','claude','agy','zcode')),
        ADD COLUMN chat_model text NOT NULL DEFAULT '', ADD COLUMN chat_thinking text NOT NULL DEFAULT '';
    ALTER TABLE bot_sessions ADD COLUMN chat_model text NOT NULL DEFAULT '', ADD COLUMN chat_thinking text NOT NULL DEFAULT '';
    -- Take a final snapshot of each user's previous conversation preference.
    UPDATE bots b SET chat_engine=CASE WHEN a.engine='builtin_pi' THEN 'pi' ELSE a.engine END, chat_model=a.model, chat_thinking=a.thinking
    FROM agent_nodes n JOIN node_agents a ON (a.user_id,a.node_id)=(n.user_id,n.id)
      AND a.engine=coalesce(n.default_worker_engine,'pi') AND a.enabled AND a.ready
    WHERE n.id='cloud' AND b.user_id=n.user_id AND a.engine IN ('builtin_pi','pi','codex','claude','agy','zcode');
    UPDATE bot_sessions s SET chat_model=a.model,chat_thinking=a.thinking FROM node_agents a
      WHERE a.user_id=s.user_id AND a.node_id='cloud' AND a.engine=coalesce(s.chat_engine,'pi');
    UPDATE bot_sessions SET chat_engine='pi' WHERE chat_engine IS NULL;
    -- Keep the original user-installed Pi settings if both spellings existed on one node.
    INSERT INTO platform_settings(key,value)
    SELECT 'stage2.previous_pi.'||a.user_id||'.'||a.node_id,to_jsonb(a)::text FROM node_agents a
      WHERE a.engine='pi' AND EXISTS(SELECT 1 FROM node_agents b WHERE (b.user_id,b.node_id)=(a.user_id,a.node_id) AND b.engine='builtin_pi')
    ON CONFLICT DO NOTHING;
    ALTER TABLE node_agents DISABLE TRIGGER clear_node_default_worker;
    DELETE FROM node_agents a USING node_agents b WHERE (a.user_id,a.node_id)=(b.user_id,b.node_id)
      AND a.engine='pi' AND b.engine='builtin_pi';
    UPDATE node_agents SET engine='pi' WHERE engine='builtin_pi';
    ALTER TABLE node_agents ENABLE TRIGGER clear_node_default_worker;
    UPDATE agent_nodes SET default_worker_engine='pi' WHERE default_worker_engine='builtin_pi';
    UPDATE agent_nodes SET detected_engines=ARRAY(SELECT DISTINCT unnest(array_replace(detected_engines,'builtin_pi','pi')) ORDER BY 1) WHERE 'builtin_pi'=ANY(detected_engines);
    UPDATE agent_nodes n SET agent_probes=(SELECT jsonb_agg(CASE WHEN item->>'engine'='builtin_pi' THEN jsonb_set(item,'{engine}','"pi"') ELSE item END ORDER BY pos)
        FROM jsonb_array_elements(n.agent_probes) WITH ORDINALITY p(item,pos)
        WHERE item->>'engine'<>'builtin_pi' OR NOT n.agent_probes @> '[{"engine":"pi"}]')
        WHERE n.agent_probes @> '[{"engine":"builtin_pi"}]';
    UPDATE bots SET default_engine='pi' WHERE default_engine='builtin_pi';
    UPDATE bots SET last_engine='pi' WHERE last_engine='builtin_pi';
    UPDATE workers SET engine='pi' WHERE engine='builtin_pi';
    UPDATE worker_commands SET payload=jsonb_set(payload,'{job,engine}','"pi"') WHERE payload#>>'{job,engine}'='builtin_pi';
    ALTER TABLE llm_usage_records DROP CONSTRAINT llm_usage_records_source_check;
    UPDATE llm_usage_records SET source='pi' WHERE source='builtin_pi';
    ALTER TABLE llm_usage_records ADD CONSTRAINT llm_usage_records_source_check CHECK ((source = ANY (ARRAY['pi'::text, 'api'::text])));
    ALTER TABLE node_agents DROP CONSTRAINT node_agents_engine_check;
    ALTER TABLE node_agents ADD CONSTRAINT node_agents_engine_check CHECK ((engine = ANY (ARRAY['pi'::text, 'codex'::text, 'claude'::text, 'custom'::text, 'agy'::text, 'zcode'::text])));
    ALTER TABLE agent_nodes DROP CONSTRAINT agent_nodes_default_worker_engine_check;
    ALTER TABLE agent_nodes ADD CONSTRAINT agent_nodes_default_worker_engine_check CHECK (((default_worker_engine IS NULL) OR (default_worker_engine = ANY (ARRAY['pi'::text, 'codex'::text, 'claude'::text, 'custom'::text, 'agy'::text, 'zcode'::text]))));
    CREATE OR REPLACE FUNCTION skiff_worker_terminal_cleanup() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.status IN ('succeeded','failed','canceled')
       AND (TG_OP='INSERT' OR OLD.status NOT IN ('succeeded','failed','canceled')) THEN
        DELETE FROM worker_commands
        WHERE user_id=NEW.user_id AND worker_id=NEW.id
          AND (delivered_at IS NOT NULL OR command_type='worker_resume');
    END IF;
    RETURN NEW;
END $$;
CREATE TABLE worker_workspace_cleanups (
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    worker_id text NOT NULL,
    remove_workspace boolean NOT NULL,
    PRIMARY KEY(user_id,worker_id)
);

CREATE FUNCTION enqueue_worker_workspace_cleanup() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        IF OLD.node_id='cloud' AND EXISTS (SELECT 1 FROM users WHERE id=OLD.user_id) THEN
            INSERT INTO worker_workspace_cleanups VALUES(OLD.user_id,OLD.id,true)
            ON CONFLICT(user_id,worker_id) DO UPDATE SET remove_workspace=true;
        END IF;
    ELSIF NEW.node_id='cloud' AND NEW.status IN ('succeeded','failed','canceled') THEN
        INSERT INTO worker_workspace_cleanups VALUES(NEW.user_id,NEW.id,false) ON CONFLICT DO NOTHING;
    END IF;
    RETURN NULL;
END $$;
CREATE TRIGGER worker_workspace_cleanup AFTER INSERT OR DELETE OR UPDATE OF status ON workers
FOR EACH ROW EXECUTE FUNCTION enqueue_worker_workspace_cleanup();

    INSERT INTO worker_workspace_cleanups SELECT user_id,worker_id,false FROM cloud_worker_cleanups;
    DROP TABLE cloud_worker_cleanups;
    CREATE FUNCTION lock_new_chat_defaults() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.chat_engine IS NULL THEN
        SELECT chat_engine,chat_model,chat_thinking INTO NEW.chat_engine,NEW.chat_model,NEW.chat_thinking
        FROM bots WHERE (user_id,id)=(NEW.user_id,NEW.bot_id);
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER lock_new_chat_defaults BEFORE INSERT ON bot_sessions FOR EACH ROW EXECUTE FUNCTION lock_new_chat_defaults();
    UPDATE schema_migrations SET checksum='2fdbeb92c26d2d31e1c2b94718dc1826b39f875d2a274317e74f0277263d06cd' WHERE version='001_initial.sql';
END $stage2$;
COMMIT;
