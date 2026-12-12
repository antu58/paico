-- Run using psql -v ON_ERROR_STOP=1 after quiescing all Skiff writers.
BEGIN;
SELECT pg_advisory_xact_lock(4075139);
DO $upgrade$
DECLARE baseline text;
BEGIN
    SELECT checksum INTO STRICT baseline FROM schema_migrations WHERE version='001_initial.sql' FOR UPDATE;
    IF baseline='c617084b421683a6fb198ba1676ce65d28d74435ef2f2adba8032edc1d1beefa' THEN RETURN; END IF;
    IF baseline<>'2fdbeb92c26d2d31e1c2b94718dc1826b39f875d2a274317e74f0277263d06cd' THEN RAISE EXCEPTION 'unexpected connector baseline checksum %', baseline; END IF;

    ALTER TABLE connectors
        ADD COLUMN bot_id text,
        ADD COLUMN public_id text UNIQUE,
        ADD COLUMN inbound_secret_ciphertext text NOT NULL DEFAULT '',
        ADD COLUMN inbound_secret_hint text NOT NULL DEFAULT '',
        ADD COLUMN callback_secret_ciphertext text NOT NULL DEFAULT '',
        ADD COLUMN default_session_id text,
        ADD COLUMN last_called_at timestamptz,
        ADD COLUMN last_signature_valid boolean,
        ADD COLUMN last_status text NOT NULL DEFAULT '',
        ADD COLUMN last_session_id text,
        ADD COLUMN last_delivery_id text,
        ADD COLUMN total_calls integer NOT NULL DEFAULT 0,
        ADD COLUMN created_at timestamptz NOT NULL DEFAULT now();
    -- Legacy IM grants were narrower than unrestricted conversations. Preserve
    -- their allowed senders and credentials and require an explicit re-enable.
    UPDATE connectors c SET bot_id=coalesce(
        (SELECT min(b.id) FROM connector_bindings cb JOIN bots b ON (b.user_id,b.id)=(cb.user_id,cb.bot_id)
         WHERE (cb.user_id,cb.connector_id)=(c.user_id,c.id) AND b.deleted_at IS NULL AND b.deleting_at IS NULL
         HAVING count(DISTINCT b.id)=1),
        (SELECT b.id FROM bots b WHERE b.user_id=c.user_id AND b.deleted_at IS NULL AND b.deleting_at IS NULL
         ORDER BY (b.kind='secretary') DESC,b.id LIMIT 1)),
        enabled=false,last_test_ok=NULL,last_tested_at=NULL,last_test_error='',
        config=CASE WHEN kind='webhook' THEN
            jsonb_set(c.config||'{"inbound_enabled":false,"outbound_enabled":true,"reply_callback":false}'::jsonb,'{events}',
                coalesce(c.config->'events','[]'::jsonb)-'message.created')
        ELSE c.config || CASE WHEN kind='wechat' THEN '{"legacy_wechat_credential":true}'::jsonb ELSE '{}'::jsonb END
             || jsonb_build_object('allowed_senders',coalesce(
            (SELECT jsonb_agg(DISTINCT sender_open_id ORDER BY sender_open_id) FROM connector_bindings cb
             WHERE (cb.user_id,cb.connector_id)=(c.user_id,c.id) AND cb.sender_open_id<>''),'[]'::jsonb)) END;
    IF EXISTS(SELECT 1 FROM connectors WHERE bot_id IS NULL) THEN
        RAISE EXCEPTION 'existing connector account has no active member; assign a member before retrying';
    END IF;
    ALTER TABLE connectors ALTER COLUMN bot_id SET NOT NULL,
        ADD UNIQUE (user_id,bot_id,id),
        ADD FOREIGN KEY (user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE;
    ALTER TABLE connectors ADD CONSTRAINT connector_webhook_direction CHECK (kind<>'webhook' OR config @> '{"inbound_enabled":true}' OR config @> '{"outbound_enabled":true}'),
        ADD CONSTRAINT connector_webhook_identity CHECK ((public_id IS NULL OR (kind='webhook' AND inbound_secret_ciphertext<>'')) AND
        (kind<>'webhook' OR NOT config @> '{"inbound_enabled":true}' OR public_id IS NOT NULL));
    -- These queued global payloads were admitted before a member boundary existed.
    DELETE FROM connector_webhook_queue;
    INSERT INTO connectors(user_id,bot_id,id,kind,name,enabled,config,public_id,inbound_secret_ciphertext,inbound_secret_hint,
        callback_secret_ciphertext,default_session_id,last_called_at,last_signature_valid,last_status,last_session_id,last_delivery_id,total_calls,created_at,updated_at)
    SELECT user_id,bot_id,id,'webhook',name,enabled,
        jsonb_build_object('legacy_inbound_token',true,'inbound_enabled',true,'outbound_enabled',callback_url<>'','reply_callback',callback_url<>'',
            'adapter',adapter,'permission',permission,'session_mode',session_mode,'rate_limit_per_hour',rate_limit_per_hour,
            'target_url',callback_url,'http_method','POST','signing_header','X-Skiff-Signature','events','[]'::jsonb),
        public_id,secret_ciphertext,secret_hint,CASE WHEN callback_url<>'' THEN secret_ciphertext ELSE '' END,
        default_session_id,last_called_at,last_signature_valid,last_status,last_session_id,last_delivery_id,total_calls,created_at,updated_at
    FROM bot_webhooks;

    DROP TRIGGER connector_message_webhook ON session_messages;
    DROP TRIGGER remove_deleted_bot_webhooks ON bots;
    DROP FUNCTION remove_deleted_bot_webhooks();
    DROP INDEX connectors_wechat_callback_id;
    ALTER TABLE bot_webhook_event_sessions ADD COLUMN user_id text;
    UPDATE bot_webhook_event_sessions e SET user_id=w.user_id FROM bot_webhooks w WHERE w.id=e.webhook_id;
    ALTER TABLE bot_webhook_event_sessions ALTER COLUMN user_id SET NOT NULL,
        DROP CONSTRAINT bot_webhook_event_sessions_webhook_id_fkey,
        ADD CONSTRAINT bot_webhook_event_sessions_webhook_id_fkey FOREIGN KEY(user_id,webhook_id) REFERENCES connectors(user_id,id) ON DELETE CASCADE;
    ALTER TABLE bot_webhook_deliveries DROP CONSTRAINT bot_webhook_deliveries_webhook_id_fkey,
        ADD CONSTRAINT bot_webhook_deliveries_webhook_id_fkey FOREIGN KEY(user_id,bot_id,webhook_id) REFERENCES connectors(user_id,bot_id,id) ON DELETE CASCADE;
    DROP TABLE bot_webhooks;
    DROP TABLE connector_notifications,connector_bindings;

CREATE UNIQUE INDEX connector_inbound_id ON connectors(id) WHERE public_id IS NOT NULL;
CREATE UNIQUE INDEX connector_provider_account ON connectors(kind,app_id) WHERE enabled AND kind IN ('feishu','wechat') AND app_id<>'';
CREATE VIEW bot_webhooks AS
SELECT id,user_id,bot_id,public_id,name,config->>'adapter' AS adapter,config->>'permission' AS permission,
       config @> '{"legacy_inbound_token":true}' AS legacy_inbound_token,
       config->>'session_mode' AS session_mode,(config->>'rate_limit_per_hour')::integer AS rate_limit_per_hour,
       CASE WHEN enabled AND config @> '{"outbound_enabled":true,"reply_callback":true}'
            THEN config->>'target_url' ELSE '' END AS callback_url,
       enabled AND config @> '{"inbound_enabled":true}' AS enabled,
       inbound_secret_ciphertext AS secret_ciphertext,inbound_secret_hint AS secret_hint,
       default_session_id,last_called_at,last_signature_valid,last_status,last_session_id,last_delivery_id,total_calls,created_at,updated_at
FROM connectors WHERE kind='webhook' AND public_id IS NOT NULL;

ALTER TABLE bot_sessions
    ADD COLUMN connector_id text,
    ADD COLUMN connector_kind text CHECK (connector_kind IN ('feishu','wechat','webhook')),
    ADD COLUMN external_chat_id text,
    ADD COLUMN closed_at timestamptz,
    ADD FOREIGN KEY (user_id,bot_id,connector_id) REFERENCES connectors(user_id,bot_id,id) ON DELETE SET NULL (connector_id);

CREATE TABLE connector_conversations (
    user_id text NOT NULL,
    bot_id text NOT NULL,
    connector_id text NOT NULL,
    external_chat_id text NOT NULL,
    chat_type text NOT NULL CHECK (chat_type IN ('p2p','group')),
    session_id text NOT NULL UNIQUE,
    last_activity_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (user_id,connector_id,external_chat_id),
    FOREIGN KEY (user_id,bot_id,connector_id) REFERENCES connectors(user_id,bot_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id,bot_id,session_id) REFERENCES bot_sessions(user_id,bot_id,id) ON DELETE CASCADE
);

CREATE TABLE connector_inbox (
    seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id text NOT NULL,
    connector_id text NOT NULL,
    bot_id text NOT NULL,
    session_id text,
    external_chat_id text NOT NULL,
    external_message_id text NOT NULL,
    reply_id text NOT NULL,
    sender_id text NOT NULL,
    source_app_id text NOT NULL,
    sent_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    body text NOT NULL,
    state text NOT NULL CHECK (state IN ('queued','running','merged','reply','sending','done')),
    turn_id text,
    reply_text text NOT NULL DEFAULT '',
    attempts integer NOT NULL DEFAULT 0,
    available_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id,connector_id,external_message_id),
    FOREIGN KEY (user_id,bot_id,connector_id) REFERENCES connectors(user_id,bot_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id,bot_id,session_id) REFERENCES bot_sessions(user_id,bot_id,id) ON DELETE SET NULL (session_id)
);
CREATE INDEX connector_inbox_ready ON connector_inbox(seq) WHERE state='queued';
CREATE INDEX connector_inbox_session ON connector_inbox(session_id,seq) WHERE state='queued';
CREATE INDEX connector_inbox_delivery ON connector_inbox(user_id,connector_id,external_chat_id,seq) WHERE state IN ('reply','sending','queued','running');

-- Device confirmations can arrive after the model has already answered the IM.
-- An active IM turn includes the same hint in its correlated provider reply.
CREATE FUNCTION enqueue_im_attention() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO connector_inbox(user_id,bot_id,connector_id,session_id,external_chat_id,external_message_id,source_app_id,reply_id,sender_id,body,state,reply_text)
    SELECT c.user_id,c.bot_id,c.id,NEW.id,v.external_chat_id,'skiff.attention.'||gen_random_uuid(),c.app_id,'','','','reply','需要你在轻舟工作台确认，请打开此会话处理。'
    FROM connector_conversations v JOIN connectors c ON (c.user_id,c.id,c.bot_id)=(v.user_id,v.connector_id,v.bot_id)
    WHERE v.session_id=NEW.id AND c.enabled AND NEW.deleting_at IS NULL AND NEW.closed_at IS NULL
      AND v.last_activity_at>clock_timestamp()-interval '12 hours'
      AND NOT EXISTS(SELECT 1 FROM connector_inbox i WHERE i.session_id=NEW.id AND i.state='running');
    RETURN NEW;
END $$;
CREATE TRIGGER im_attention AFTER UPDATE OF needs_you ON bot_sessions FOR EACH ROW
    WHEN (NEW.needs_you AND NOT OLD.needs_you) EXECUTE FUNCTION enqueue_im_attention();

    -- The old callback already acknowledged or attempted these message IDs.
    -- Retain their deduplication identity without re-executing them.
    INSERT INTO connector_inbox(user_id,bot_id,connector_id,external_message_id,external_chat_id,reply_id,sender_id,source_app_id,body,state)
        SELECT r.user_id,c.bot_id,r.connector_id,r.message_id,'','','',c.app_id,'','done' FROM connector_receipts r
        JOIN connectors c ON (c.user_id,c.id)=(r.user_id,r.connector_id);
    DROP TABLE connector_receipts;
    UPDATE bot_sessions s SET connector_id=d.webhook_id,connector_kind='webhook'
        FROM (SELECT DISTINCT user_id,bot_id,session_id,webhook_id FROM bot_webhook_deliveries WHERE session_id IS NOT NULL) d
        WHERE (s.user_id,s.bot_id,s.id)=(d.user_id,d.bot_id,d.session_id);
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
      WHEN 'workers' THEN resource := 'worker'; event_type := 'worker.updated';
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
    IF event_type IS NULL THEN event_type := resource || CASE TG_OP WHEN 'INSERT' THEN '.created' WHEN 'DELETE' THEN '.deleted' ELSE '.updated' END; END IF;
    IF recipient IS NOT NULL THEN
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        VALUES(event_type,recipient,resource,resource_key,summary);
    END IF;
    RETURN NULL;
END $$;
CREATE OR REPLACE FUNCTION enqueue_connector_webhook() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE event_name text; recipient text; member text; data jsonb;
BEGIN
    IF TG_TABLE_NAME='workers' THEN
        IF NEW.status NOT IN ('succeeded','failed','canceled') THEN RETURN NEW; END IF;
        IF TG_OP='UPDATE' AND OLD.status IN ('succeeded','failed','canceled') THEN RETURN NEW; END IF;
        recipient := NEW.user_id;
        member := NEW.bot_id;
        event_name := CASE WHEN NEW.status='failed' THEN 'worker.failed' ELSE 'worker.completed' END;
        data := jsonb_build_object('worker_id',NEW.id,'bot_id',member,'project_id',NEW.project_id,'status',NEW.status);
    ELSE
        IF NEW.kind<>'schedule.failed' OR NEW.status<>'pending' THEN RETURN NEW; END IF;
        IF TG_OP='UPDATE' AND OLD.status='pending' AND OLD.attempts=NEW.attempts THEN RETURN NEW; END IF;
        recipient := NEW.user_id;
        SELECT executor_bot_id INTO member FROM scheduled_tasks WHERE user_id=recipient AND id=NEW.resource_id;
        event_name := 'schedule.failed';
        data := jsonb_build_object('schedule_id',NEW.resource_id,'notification_id',NEW.id,'bot_id',member);
    END IF;
    INSERT INTO connector_webhook_queue(user_id,connector_id,event,payload)
        SELECT c.user_id,c.id,event_name,data || jsonb_build_object('event',event_name,'occurred_at',clock_timestamp())
        FROM connectors c WHERE c.user_id=recipient AND c.bot_id=member AND c.kind='webhook' AND c.enabled
          AND c.config @> '{"outbound_enabled":true}' AND c.config->'events' ? event_name;
    RETURN NEW;
END $$;
CREATE FUNCTION remove_deleted_bot_connectors() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM connectors WHERE user_id=NEW.user_id AND bot_id=NEW.id;
    RETURN NEW;
END $$;
CREATE TRIGGER remove_deleted_bot_connectors AFTER UPDATE OF deleted_at ON bots FOR EACH ROW WHEN (NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL) EXECUTE FUNCTION remove_deleted_bot_connectors();
CREATE TRIGGER bot_webhook_event AFTER INSERT OR DELETE OR UPDATE ON connectors FOR EACH ROW EXECUTE FUNCTION enqueue_bot_webhook_event();
    UPDATE schema_migrations SET checksum='c617084b421683a6fb198ba1676ce65d28d74435ef2f2adba8032edc1d1beefa' WHERE version='001_initial.sql';
END $upgrade$;
COMMIT;
