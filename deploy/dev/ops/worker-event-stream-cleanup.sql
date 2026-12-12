-- Stop Core writers and take a verified backup before applying.
BEGIN;
SELECT pg_advisory_xact_lock(4075139);
DO $upgrade$
DECLARE baseline text;
BEGIN
    SELECT checksum INTO STRICT baseline FROM schema_migrations WHERE version='001_initial.sql' FOR UPDATE;
    IF baseline='34c40c3db79472b8bb7cfdb14f4a445fd4436cb47d71d9210573349a2235fb79' THEN RETURN; END IF;
    IF baseline<>'98194561293f48796cf648da65c64ec1a209a6df1fbb455138335c1a551a696d' THEN
        RAISE EXCEPTION 'unexpected worker event baseline checksum %', baseline;
    END IF;

ALTER TABLE bot_collaboration_turns ADD COLUMN attempts integer NOT NULL DEFAULT 0 CHECK (attempts>=0);
DROP TRIGGER worker_session_receipt ON workers;
DROP FUNCTION skiff_worker_receipt();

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
  RETURN NEW;
END $$;

-- Domain facts are committed alongside the state change. This outbox has
-- no dependency on whether a Pai currently subscribes to that fact.
CREATE TABLE domain_event_outbox (
    message_id text PRIMARY KEY,
    source text NOT NULL,
    type text NOT NULL CHECK (type IN ('device.joined','device.online','device.offline','worker.dispatched','worker.waiting_user','worker.succeeded','worker.failed','worker.canceled')),
    subject text NOT NULL CHECK (subject='skiff.events.'||type),
    occurred_at timestamptz NOT NULL,
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    data jsonb NOT NULL CHECK (jsonb_typeof(data)='object')
);
CREATE INDEX domain_event_outbox_order ON domain_event_outbox(occurred_at,message_id);

-- Consumer Inbox: application of the fact and its resulting queued turns
-- must commit together, independently of transport delivery retries.
CREATE TABLE domain_event_inbox (
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    source text NOT NULL,
    message_id text NOT NULL,
    PRIMARY KEY(user_id,source,message_id)
);

-- An automatic, single-use subscription, scoped to the original Pai/session.
CREATE TABLE worker_completion_listeners (
    user_id text NOT NULL,
    worker_id text NOT NULL,
    bot_id text NOT NULL,
    session_id text NOT NULL,
    terminal_message_id text,
    terminal_at timestamptz,
    PRIMARY KEY(user_id,worker_id),
    FOREIGN KEY (user_id,worker_id) REFERENCES workers(user_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id,bot_id,session_id) REFERENCES bot_sessions(user_id,bot_id,id) ON DELETE CASCADE,
    CHECK ((terminal_message_id IS NULL)=(terminal_at IS NULL))
);
CREATE INDEX worker_completion_listener_session ON worker_completion_listeners(session_id,terminal_at) WHERE terminal_at IS NOT NULL;

CREATE FUNCTION skiff_publish_domain_event(event_id text, event_type text, account_id text, event_time timestamptz, event_data jsonb) RETURNS void LANGUAGE sql AS $$
    INSERT INTO domain_event_outbox(message_id,source,type,subject,occurred_at,user_id,data)
    VALUES(event_id,'urn:skiff:core',event_type,'skiff.events.'||event_type,event_time,account_id,event_data)
    ON CONFLICT(message_id) DO NOTHING
$$;

CREATE FUNCTION skiff_worker_domain_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    event_id text;
    event_time timestamptz;
    event_data jsonb;
BEGIN
    event_data := jsonb_build_object('worker_id',NEW.id,'bot_id',NEW.bot_id,'node_id',NEW.node_id,'session_id',NEW.session_id,'status',NEW.status);
    IF TG_OP='INSERT' THEN
        INSERT INTO worker_completion_listeners(user_id,worker_id,bot_id,session_id)
        SELECT NEW.user_id,NEW.id,s.bot_id,s.id FROM bot_sessions s
        WHERE (s.user_id,s.bot_id,s.id)=(NEW.user_id,NEW.bot_id,NEW.session_id) AND s.deleting_at IS NULL
        ON CONFLICT DO NOTHING;
        PERFORM skiff_publish_domain_event(gen_random_uuid()::text,'worker.dispatched',NEW.user_id,clock_timestamp(),event_data);
    ELSIF NEW.status=OLD.status OR OLD.status IN ('succeeded','failed','canceled') THEN
        RETURN NEW;
    END IF;
    IF NEW.status IN ('waiting_user','succeeded','failed','canceled') THEN
        event_id := gen_random_uuid()::text;
        event_time := clock_timestamp();
        PERFORM skiff_publish_domain_event(event_id,'worker.'||NEW.status,NEW.user_id,event_time,event_data);
        IF NEW.status IN ('succeeded','failed','canceled') THEN
            UPDATE worker_completion_listeners SET terminal_message_id=event_id,terminal_at=event_time
            WHERE user_id=NEW.user_id AND worker_id=NEW.id AND terminal_message_id IS NULL;
        END IF;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER worker_domain_event AFTER INSERT OR UPDATE OF status ON workers FOR EACH ROW EXECUTE FUNCTION skiff_worker_domain_event();

-- Preserve already committed snapshots (including the original subscription cutoff).
INSERT INTO domain_event_outbox(message_id,source,type,subject,occurred_at,user_id,data)
SELECT 'legacy-device:'||id,'urn:skiff:core',event_type,'skiff.events.'||event_type,created_at,user_id,
       payload || jsonb_build_object('node_id',node_id,'device_type',device_type)
FROM device_event_queue;
DROP TABLE device_event_queue;

-- Existing terminal receipts stay in their original queue. Only in-flight
-- Workers need a listener; do not replay historical terminal states.
INSERT INTO worker_completion_listeners(user_id,worker_id,bot_id,session_id)
SELECT w.user_id,w.id,w.bot_id,s.id FROM workers w JOIN bot_sessions s
    ON (s.user_id,s.bot_id,s.id)=(w.user_id,w.bot_id,w.session_id)
WHERE w.status IN ('queued','running','waiting_user') AND s.deleting_at IS NULL;

UPDATE schema_migrations SET checksum='34c40c3db79472b8bb7cfdb14f4a445fd4436cb47d71d9210573349a2235fb79' WHERE version='001_initial.sql';
END $upgrade$;
COMMIT;
