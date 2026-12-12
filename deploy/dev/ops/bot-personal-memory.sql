-- Stop Skiff writers before upgrading. Run with psql -v ON_ERROR_STOP=1.
BEGIN;
SELECT pg_advisory_xact_lock(4075139);
DO $upgrade$
DECLARE baseline text;
BEGIN
    SELECT checksum INTO STRICT baseline FROM schema_migrations WHERE version='001_initial.sql' FOR UPDATE;
    IF baseline='412970305b113278f8f71f29f69dd88fdffa87a79ab59e12e000450f9ea02870' THEN RETURN; END IF;
    IF baseline IS DISTINCT FROM '8d9a919461ffa0629a268ace643afe026f6913c9c1aa07ed6462e47a19468f86' THEN
        RAISE EXCEPTION 'unexpected personal memory baseline checksum %', baseline;
    END IF;

-- Member memory is private to the owning account and member.
ALTER TABLE users ADD COLUMN memory_upkeep_enabled boolean NOT NULL DEFAULT true;
ALTER TABLE bots ADD COLUMN last_memory_upkeep_at timestamptz,
    ADD COLUMN last_memory_upkeep_message_at timestamptz;
ALTER TABLE bot_sessions ADD COLUMN memory_seen_seq bigint NOT NULL DEFAULT 0;

CREATE TABLE bot_memory_events (
    id bigserial PRIMARY KEY,
    user_id text NOT NULL,
    bot_id text NOT NULL,
    source_session_id text,
    action text NOT NULL CHECK (action IN ('remember','forget','replace','topic_update','topic_delete','upkeep')),
    summary text NOT NULL CHECK (char_length(summary) <= 300),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY (user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE
);
CREATE INDEX bot_memory_events_member ON bot_memory_events(user_id,bot_id,id);

CREATE FUNCTION initialize_memory_seen_seq() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(hashtextextended(NEW.user_id,1));
    SELECT coalesce(max(id),0) INTO NEW.memory_seen_seq FROM bot_memory_events
        WHERE user_id=NEW.user_id AND bot_id=NEW.bot_id;
    RETURN NEW;
END $$;
CREATE TRIGGER initialize_memory_seen_seq BEFORE INSERT ON bot_sessions
    FOR EACH ROW EXECUTE FUNCTION initialize_memory_seen_seq();

-- A bounded lease fences both concurrent schedulers and late tool callbacks.
CREATE TABLE bot_memory_upkeep_leases (
    user_id text NOT NULL,
    bot_id text NOT NULL,
    turn_id text NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (user_id,bot_id),
    FOREIGN KEY (user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE
);

CREATE OR REPLACE FUNCTION enqueue_workspace_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    before_row jsonb;
    row_data jsonb;
    event_type text;
    resource text;
    resource_key text;
    recipient text;
    summary jsonb;
    operation text := lower(TG_OP);
BEGIN
    IF TG_OP <> 'INSERT' THEN before_row := to_jsonb(OLD); END IF;
    IF TG_OP = 'DELETE' THEN row_data := before_row; ELSE row_data := to_jsonb(NEW); END IF;
    IF TG_OP = 'UPDATE' THEN
        IF row_data = before_row THEN RETURN NEW; END IF;
        -- Private housekeeping watermarks have no client-visible state.
        IF TG_TABLE_NAME='bots' AND row_data - 'last_memory_upkeep_at' - 'last_memory_upkeep_message_at' =
            before_row - 'last_memory_upkeep_at' - 'last_memory_upkeep_message_at' THEN RETURN NEW; END IF;
        IF TG_TABLE_NAME='bot_sessions' AND row_data - 'memory_seen_seq' = before_row - 'memory_seen_seq' THEN RETURN NEW; END IF;
    END IF;
    recipient := row_data->>'user_id';
    resource_key := row_data->>'id';
    summary := jsonb_build_object('operation', operation);
    CASE TG_TABLE_NAME
      WHEN 'agent_nodes' THEN
        IF TG_OP = 'UPDATE' AND (row_data - 'last_seen' - 'connection_expires_at' #- '{metrics,sampled_at}') = (before_row - 'last_seen' - 'connection_expires_at' #- '{metrics,sampled_at}') THEN RETURN NEW; END IF;
        resource := 'node';
        event_type := CASE TG_OP WHEN 'INSERT' THEN 'node.registered' WHEN 'DELETE' THEN 'node.deleted' ELSE 'node.updated' END;
        summary := summary || jsonb_build_object('online', row_data->'online', 'device_type', row_data->'device_type', 'last_seen', row_data->'last_seen', 'created_at', row_data->'created_at', 'default_worker_engine', row_data->'default_worker_engine', 'alias', row_data->'alias');
      WHEN 'node_agents' THEN
        resource := 'node_agent'; event_type := 'node.agent.updated';
        summary := summary || jsonb_build_object('node_id',row_data->'node_id','engine',row_data->'engine','auth_status',row_data->'auth_status','ready',row_data->'ready','model',row_data->'model','thinking',row_data->'thinking');
      WHEN 'projects' THEN resource := 'project';
      WHEN 'project_nodes' THEN resource := 'project'; event_type := 'project.updated'; resource_key := row_data->>'project_id';
      WHEN 'project_groups' THEN resource := 'project_group';
      WHEN 'bots' THEN
        resource := 'bot';
        IF TG_OP = 'UPDATE' AND row_data->>'deleted_at' IS NOT NULL AND before_row->>'deleted_at' IS NULL THEN event_type := 'bot.deleted'; END IF;
      WHEN 'bot_skills' THEN resource := 'bot'; event_type := 'bot.updated'; resource_key := row_data->>'bot_id';
      WHEN 'bot_sessions' THEN
        resource := 'session'; event_type := 'session.updated';
        summary := summary || jsonb_build_object('bot_id',row_data->'bot_id','status',row_data->'status','has_unread',row_data->'has_unread','unread_count',row_data->'unread_count','needs_you',row_data->'needs_you');
        IF (TG_OP = 'UPDATE' AND (row_data->'bootstrap_state' IS DISTINCT FROM before_row->'bootstrap_state'
              OR row_data->'group_state' IS DISTINCT FROM before_row->'group_state'
              OR row_data->'execution_state' IS DISTINCT FROM before_row->'execution_state'
              OR row_data->'needs_you' IS DISTINCT FROM before_row->'needs_you'))
           OR (TG_OP = 'INSERT' AND (row_data->>'needs_you')::boolean) THEN
            INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            VALUES('question.updated',recipient,'session',resource_key,summary);
        END IF;
      WHEN 'session_messages' THEN
        resource := 'message'; event_type := 'message.created';
        SELECT user_id INTO recipient FROM bot_sessions WHERE id=row_data->>'session_id';
        summary := summary || jsonb_build_object('session_id',row_data->'session_id','role',row_data->'role');
      WHEN 'workers' THEN
        resource := 'worker'; event_type := 'worker.updated';
        IF TG_OP <> 'UPDATE' OR (NEW.project_id,NEW.status,NEW.task_title,NEW.task_description,NEW.session_id,NEW.updated_at,NEW.started_at)
            IS DISTINCT FROM (OLD.project_id,OLD.status,OLD.task_title,OLD.task_description,OLD.session_id,OLD.updated_at,OLD.started_at) THEN
            INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
                SELECT 'project.updated',recipient,'project',task.project_id,
                    jsonb_build_object('operation','update','worker_id',resource_key)
                FROM (VALUES (row_data->>'project_id',row_data->>'status'),
                             (before_row->>'project_id',before_row->>'status')) AS task(project_id,status)
                WHERE task.project_id IS NOT NULL AND task.status IN ('queued','running','waiting_user')
                GROUP BY task.project_id;
        END IF;
      WHEN 'items' THEN
        resource := 'item'; event_type := 'item.updated';
        IF (TG_OP = 'INSERT' AND row_data->>'question_card' IS NOT NULL)
           OR (TG_OP = 'UPDATE' AND (row_data->'question_card' IS DISTINCT FROM before_row->'question_card' OR (row_data->>'question_card' IS NOT NULL AND row_data->'status' IS DISTINCT FROM before_row->'status'))) THEN
            INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            VALUES('question.updated',recipient,'item',resource_key,summary);
        END IF;
      WHEN 'skills' THEN resource := 'skill'; event_type := 'skill.updated';
      WHEN 'skill_versions' THEN resource := 'skill'; event_type := 'skill.updated'; resource_key := row_data->>'skill_id';
      WHEN 'connectors' THEN resource := 'connector'; event_type := 'connector.updated';
      ELSE RAISE EXCEPTION 'unknown event source %', TG_TABLE_NAME;
    END CASE;
    -- Card labels follow the live session and device names. A member rename
    -- already refreshes projects through the ordinary bot change projection.
    IF TG_OP = 'UPDATE' AND (
            (TG_TABLE_NAME='agent_nodes' AND (row_data->'name' IS DISTINCT FROM before_row->'name'
                OR row_data->'alias' IS DISTINCT FROM before_row->'alias')) OR
            (TG_TABLE_NAME='bot_sessions' AND row_data->'title' IS DISTINCT FROM before_row->'title')) THEN
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            SELECT DISTINCT 'project.updated',recipient,'project',w.project_id,jsonb_build_object('operation','update')
            FROM workers w WHERE w.user_id=recipient AND w.project_id IS NOT NULL
              AND w.status IN ('queued','running','waiting_user')
              AND ((TG_TABLE_NAME='agent_nodes' AND w.node_id=resource_key)
                   OR (TG_TABLE_NAME='bot_sessions' AND w.session_id=resource_key));
    END IF;
    IF event_type IS NULL THEN event_type := resource || CASE TG_OP WHEN 'INSERT' THEN '.created' WHEN 'DELETE' THEN '.deleted' ELSE '.updated' END; END IF;
    IF recipient IS NOT NULL THEN
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        VALUES(event_type,recipient,resource,resource_key,summary);
    END IF;
    RETURN NULL;
END $$;

    UPDATE schema_migrations SET checksum='412970305b113278f8f71f29f69dd88fdffa87a79ab59e12e000450f9ea02870' WHERE version='001_initial.sql';
END $upgrade$;
COMMIT;
