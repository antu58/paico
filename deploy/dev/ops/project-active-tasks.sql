-- Run with psql -v ON_ERROR_STOP=1 after stopping Skiff writers.
-- Shares the server migrator's transaction lock and baseline checksum.
BEGIN;
SELECT pg_advisory_xact_lock(4075139);
DO $upgrade$
DECLARE
    baseline text;
BEGIN
    SELECT checksum INTO STRICT baseline FROM schema_migrations WHERE version='001_initial.sql' FOR UPDATE;
    IF baseline='6e6ab33d4a8ba0bdf1886cc89a58baec0068814334a568ac05ad64a860eab4f0' THEN RETURN; END IF;
    IF baseline<>'6773319b443c84f96ecbdf565b6226dca4ebd1f1baa895f4e81bda9c139f71da' THEN
        RAISE EXCEPTION 'unexpected project active tasks baseline checksum %', baseline;
    END IF;

    ALTER TABLE bot_collaborations DROP CONSTRAINT bot_collaborations_target_session_id_key;
    ALTER TABLE workers
        ADD COLUMN collaboration_id text,
        ADD COLUMN task_title text DEFAULT ''::text NOT NULL,
        ADD COLUMN task_description text DEFAULT ''::text NOT NULL,
        ADD COLUMN started_at timestamptz,
        ADD FOREIGN KEY (user_id,collaboration_id) REFERENCES bot_collaborations(user_id,id) ON DELETE SET NULL (collaboration_id);


CREATE INDEX collaboration_target_session ON bot_collaborations(user_id,target_session_id);

CREATE INDEX workers_project_active ON workers (user_id, project_id, created_at DESC, id)
    WHERE project_id IS NOT NULL AND status IN ('queued','running','waiting_user');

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
    IF TG_OP = 'UPDATE' AND row_data = before_row THEN RETURN NEW; END IF;
    recipient := row_data->>'user_id';
    resource_key := row_data->>'id';
    summary := jsonb_build_object('operation', operation);
    CASE TG_TABLE_NAME
      WHEN 'agent_nodes' THEN
        IF TG_OP = 'UPDATE' AND (row_data - 'last_seen' - 'connection_expires_at' #- '{metrics,sampled_at}') = (before_row - 'last_seen' - 'connection_expires_at' #- '{metrics,sampled_at}') THEN RETURN NEW; END IF;
        resource := 'node';
        event_type := CASE TG_OP WHEN 'INSERT' THEN 'node.registered' WHEN 'DELETE' THEN 'node.deleted' ELSE 'node.updated' END;
        summary := summary || jsonb_build_object('online', row_data->'online', 'device_type', row_data->'device_type', 'last_seen', row_data->'last_seen', 'created_at', row_data->'created_at', 'default_worker_engine', row_data->'default_worker_engine');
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
            (TG_TABLE_NAME='agent_nodes' AND row_data->'name' IS DISTINCT FROM before_row->'name') OR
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

CREATE FUNCTION skiff_worker_started_at() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.started_at IS NULL AND NEW.status IN ('running','waiting_user') THEN
        NEW.started_at := NEW.updated_at;
    END IF;
    RETURN NEW;
END $$;

CREATE FUNCTION skiff_shared_collaboration_attention(owner_id text, order_id text) RETURNS void LANGUAGE sql AS $$
    WITH attention AS (
        SELECT EXISTS(SELECT 1 FROM workers WHERE user_id=owner_id AND collaboration_id=order_id AND status='waiting_user')
            OR EXISTS(SELECT 1 FROM bot_collaborations WHERE user_id=owner_id AND parent_id=order_id AND status='waiting_user') AS waiting
    )
    UPDATE bot_collaborations c SET status=CASE WHEN attention.waiting THEN 'waiting_user' ELSE 'running' END,updated_at=clock_timestamp()
      FROM bot_sessions s,attention
     WHERE c.user_id=owner_id AND c.id=order_id AND (s.user_id,s.id)=(c.user_id,c.target_session_id)
       AND s.collaboration_id IS DISTINCT FROM c.id AND c.status IN ('running','waiting_user')
       AND (c.status='waiting_user') IS DISTINCT FROM attention.waiting
$$;

CREATE OR REPLACE FUNCTION skiff_worker_session_sync() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.session_id IS NULL THEN RETURN NEW; END IF;
  IF TG_OP='UPDATE' AND NEW.status=OLD.status AND NEW.log_summary=OLD.log_summary THEN RETURN NEW; END IF;
  IF NEW.collaboration_id IS NOT NULL THEN
    PERFORM skiff_shared_collaboration_attention(NEW.user_id,NEW.collaboration_id);
  END IF;
  IF NEW.message_id IS NOT NULL THEN
    UPDATE session_messages SET
      worker_ids=jsonb_build_array(NEW.id),
      workers=jsonb_build_array(jsonb_build_object('id',NEW.id,'status',NEW.status,
        'summary',CASE WHEN NEW.status='succeeded' THEN NEW.log_summary ELSE '' END,
        'error',CASE WHEN NEW.status='failed' THEN NEW.log_summary ELSE '' END,'updated_at',NEW.updated_at))
    WHERE id=NEW.message_id AND session_id=NEW.session_id;
    INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
      VALUES('message.created',NEW.user_id,'message',NEW.message_id,jsonb_build_object('operation','update','session_id',NEW.session_id,'role','assistant'));
  END IF;
  IF NEW.status IN ('succeeded','failed','canceled','waiting_user') THEN
    UPDATE bot_sessions s SET status=CASE WHEN active_turn_id IS NOT NULL OR EXISTS(
      SELECT 1 FROM workers w WHERE w.user_id=NEW.user_id AND w.session_id=s.id AND w.status IN ('queued','running'))
      THEN 'running' ELSE 'idle' END,
      needs_you=CASE WHEN NEW.status='waiting_user' THEN true ELSE skiff_session_pending(s.id) END,
      unread_count=unread_count+1,has_unread=true,last_message_at=now(),
      last_message_preview=CASE WHEN NEW.status='waiting_user' THEN '节点执行需要你确认' WHEN NEW.status='succeeded' THEN '任务已完成' WHEN NEW.status='failed' THEN '任务执行失败' ELSE '任务已取消' END,
      updated_at=now()
    WHERE id=NEW.session_id AND user_id=NEW.user_id;
  ELSE
    UPDATE bot_sessions SET status='running',needs_you=skiff_session_pending(id),updated_at=now() WHERE id=NEW.session_id AND user_id=NEW.user_id;
  END IF;
  IF NEW.status IN ('succeeded','failed','canceled') AND (TG_OP='INSERT' OR OLD.status NOT IN ('succeeded','failed','canceled')) THEN
    INSERT INTO session_messages(id,session_id,role,content,created_at)
    VALUES(md5(NEW.id||'worker-final'),NEW.session_id,'assistant',
      CASE NEW.status WHEN 'succeeded' THEN '节点任务已完成' WHEN 'failed' THEN '节点任务执行失败' ELSE '节点任务已取消' END
      || CASE WHEN NEW.log_summary='' THEN '。' ELSE '：'||NEW.log_summary END,clock_timestamp())
    ON CONFLICT(id) DO NOTHING;
  END IF;
  RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION skiff_worker_receipt() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.session_id IS NULL OR NEW.status NOT IN ('succeeded','failed','canceled') THEN RETURN NEW; END IF;
    IF TG_OP='UPDATE' AND OLD.status IN ('succeeded','failed','canceled') THEN RETURN NEW; END IF;
    IF EXISTS (SELECT 1 FROM bot_collaborations c JOIN bot_sessions s ON (s.user_id,s.id)=(c.user_id,c.target_session_id)
        WHERE c.user_id=NEW.user_id AND s.id=NEW.session_id AND c.id=coalesce(NEW.collaboration_id,s.collaboration_id) AND c.status='canceled') THEN RETURN NEW; END IF;
    IF EXISTS (SELECT 1 FROM session_messages WHERE session_id=NEW.session_id AND webhook_origin)
       OR EXISTS (SELECT 1 FROM bot_webhook_deliveries WHERE user_id=NEW.user_id AND session_id=NEW.session_id)
       OR EXISTS (SELECT 1 FROM bot_webhook_event_sessions WHERE session_id=NEW.session_id) THEN RETURN NEW; END IF;
    INSERT INTO bot_collaboration_turns(id,user_id,worker_id,session_id,kind,body)
    SELECT md5(NEW.user_id||':'||NEW.id||':worker-wake'),NEW.user_id,NEW.id,s.id,'worker_receipt',
        left(concat_ws(' ',NEW.status,left(NEW.log_summary,1200)),1300)
      FROM bot_sessions s WHERE s.user_id=NEW.user_id AND s.id=NEW.session_id AND s.deleting_at IS NULL
    ON CONFLICT DO NOTHING;
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION skiff_collaboration_sync() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    receipt boolean;
    card jsonb;
BEGIN
    IF TG_OP='DELETE' THEN
        DELETE FROM session_messages WHERE session_id=OLD.origin_session_id AND id=OLD.origin_message_id;
        IF OLD.status='waiting_user' THEN
            IF OLD.parent_id IS NOT NULL THEN PERFORM skiff_shared_collaboration_attention(OLD.user_id,OLD.parent_id); END IF;
            UPDATE bot_sessions SET needs_you=skiff_session_pending(id) WHERE id=OLD.origin_session_id AND user_id=OLD.user_id;
        END IF;
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        VALUES('collaboration.updated',OLD.user_id,'collaboration',OLD.id,jsonb_build_object('operation','delete','session_id',OLD.origin_session_id));
        RETURN OLD;
    END IF;
    IF TG_OP='UPDATE' AND (to_jsonb(NEW)-'fallback_summary')=(to_jsonb(OLD)-'fallback_summary') THEN RETURN NEW; END IF;
    card := jsonb_build_object('kind','bot-collaboration','collaboration',jsonb_build_object(
        'id',NEW.id,'kind',NEW.kind,'from_bot_id',NEW.from_bot_id,'to_bot_id',NEW.to_bot_id,
        'origin_session_id',NEW.origin_session_id,'target_session_id',NEW.target_session_id,'project_id',NEW.project_id,
        'title',NEW.title,'status',NEW.status,'progress_note',NEW.progress_note,'result_summary',NEW.result_summary,'error_message',NEW.error_message));
    UPDATE session_messages SET question_card=card
      WHERE id=NEW.origin_message_id AND session_id=NEW.origin_session_id AND question_card IS DISTINCT FROM card;
    receipt := NEW.status IN ('completed','failed') AND (TG_OP='INSERT' OR OLD.status<>NEW.status);
    IF receipt OR TG_OP='INSERT' OR (OLD.status<>NEW.status AND 'waiting_user' IN (OLD.status,NEW.status)) THEN
        UPDATE bot_sessions SET needs_you=CASE
              WHEN NEW.status='waiting_user' THEN true
              WHEN TG_OP='UPDATE' AND OLD.status='waiting_user' THEN skiff_session_pending(id)
              ELSE needs_you END,
            unread_count=unread_count+receipt::int, has_unread=has_unread OR receipt,
            last_message_at=CASE WHEN receipt OR TG_OP='INSERT' THEN clock_timestamp() ELSE last_message_at END,
            last_message_preview=CASE WHEN receipt THEN left(COALESCE(NULLIF(NEW.result_summary,''),NEW.title),160)
                WHEN TG_OP='INSERT' THEN left(NEW.title,160) ELSE last_message_preview END, updated_at=clock_timestamp()
          WHERE user_id=NEW.user_id AND id=NEW.origin_session_id;
    END IF;
    IF NEW.parent_id IS NOT NULL AND (TG_OP='INSERT' OR OLD.status<>NEW.status) THEN
        PERFORM skiff_shared_collaboration_attention(NEW.user_id,NEW.parent_id);
    END IF;
    -- The target session's projected status can change even if its Bot has no
    -- model turn, for example when canceling a queued request.
    IF TG_OP='UPDATE' AND (NEW.status IN ('queued','running','waiting_user')) <>
                          (OLD.status IN ('queued','running','waiting_user')) THEN
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        VALUES('session.updated',NEW.user_id,'session',NEW.target_session_id,jsonb_build_object('bot_id',NEW.to_bot_id,'operation','update'));
    END IF;
    INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
    VALUES('collaboration.updated',NEW.user_id,'collaboration',NEW.id,jsonb_build_object('operation',lower(TG_OP),'session_id',NEW.origin_session_id));
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION skiff_collaboration_target_attention() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE bot_collaborations SET status=CASE WHEN NEW.needs_you THEN 'waiting_user'
            WHEN started_at IS NULL THEN 'queued' ELSE 'running' END, updated_at=clock_timestamp()
     WHERE user_id=NEW.user_id AND id=NEW.collaboration_id AND target_session_id=NEW.id
       AND ((NEW.needs_you AND status IN ('queued','running')) OR (NOT NEW.needs_you AND status='waiting_user'));
    RETURN NEW;
END $$;

CREATE TRIGGER worker_started_at BEFORE INSERT OR UPDATE OF status ON workers FOR EACH ROW EXECUTE FUNCTION skiff_worker_started_at();

    UPDATE schema_migrations SET checksum='6e6ab33d4a8ba0bdf1886cc89a58baec0068814334a568ac05ad64a860eab4f0' WHERE version='001_initial.sql';
END $upgrade$;
COMMIT;
