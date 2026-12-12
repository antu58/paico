-- Stop all Skiff writers and back up the database before this upgrade.
\set ON_ERROR_STOP on
BEGIN;
SELECT pg_advisory_xact_lock(4075139);
DO $upgrade$
DECLARE baseline text;
BEGIN
    SELECT checksum INTO STRICT baseline FROM schema_migrations WHERE version='001_initial.sql' FOR UPDATE;
    IF baseline = '5ecd78beaf0cd12f5638491e497a61368fa238e86627a6a25cb8fb2bcf228e8f' THEN RETURN; END IF;
    IF baseline <> '971d8e5be070c5a9f0fb3a01df9ef0e79f7272267ae0489ce7a3f690cc1b2602' THEN
        RAISE EXCEPTION 'unexpected project tasks baseline checksum %', baseline;
    END IF;

-- Durable project tasks and their live activities.
ALTER TABLE items
    ADD COLUMN bot_id text DEFAULT ''::text NOT NULL,
    ADD COLUMN session_id text DEFAULT ''::text NOT NULL,
    ADD COLUMN summary text DEFAULT ''::text NOT NULL,
    ADD COLUMN created_at timestamptz DEFAULT now() NOT NULL,
    ADD COLUMN updated_at timestamptz DEFAULT now() NOT NULL,
    ADD COLUMN closed_at timestamptz,
    DROP CONSTRAINT items_status_check,
    ADD CONSTRAINT items_status_check CHECK (status IN ('todo','doing','needs-you','done','canceled','blocked'));
UPDATE items SET closed_at=updated_at WHERE status='done';
CREATE INDEX items_project_status ON items(user_id,project_id,status,updated_at DESC);
CREATE INDEX items_session_status ON items(user_id,session_id,status);
CREATE INDEX items_bot_status ON items(user_id,bot_id,status);
ALTER TABLE workers ADD COLUMN task_id text,
    ADD FOREIGN KEY (user_id,task_id) REFERENCES items(user_id,id) ON DELETE SET NULL (task_id);
ALTER TABLE bot_collaborations ADD COLUMN task_id text,
    ADD FOREIGN KEY (user_id,task_id) REFERENCES items(user_id,id) ON DELETE SET NULL (task_id);
CREATE INDEX workers_task ON workers(user_id,task_id,updated_at DESC);
CREATE INDEX collaborations_task ON bot_collaborations(user_id,task_id,updated_at DESC);

CREATE FUNCTION skiff_task_timestamps() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='UPDATE' THEN NEW.updated_at := clock_timestamp(); END IF;
    IF NEW.status IN ('done','canceled') THEN
        NEW.closed_at := coalesce(NEW.closed_at,clock_timestamp());
    ELSE NEW.closed_at := NULL; END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER task_timestamps BEFORE INSERT OR UPDATE ON items
    FOR EACH ROW EXECUTE FUNCTION skiff_task_timestamps();

-- Keep project deltas and SSE in sync with the durable task projection.
-- Push notifications still originate from messages, decisions and activity results.
CREATE FUNCTION skiff_task_projection_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    before_row jsonb;
    row_data jsonb;
    recipient text;
    resource_key text;
BEGIN
    IF TG_OP <> 'INSERT' THEN before_row := to_jsonb(OLD); END IF;
    IF TG_OP = 'DELETE' THEN row_data := before_row; ELSE row_data := to_jsonb(NEW); END IF;
    IF TG_OP = 'UPDATE' AND row_data = before_row THEN RETURN NULL; END IF;
    recipient := row_data->>'user_id';
    resource_key := row_data->>'id';
    IF TG_TABLE_NAME='items' THEN
        IF row_data->>'project_id' IS NOT NULL OR before_row->>'project_id' IS NOT NULL THEN
            INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            VALUES('task.updated',recipient,'task',resource_key,jsonb_build_object('operation',lower(TG_OP)));
        END IF;
    ELSIF TG_TABLE_NAME='bot_sessions' THEN
        IF TG_OP='UPDATE' AND (row_data->'needs_you',row_data->'title') IS NOT DISTINCT FROM
            (before_row->'needs_you',before_row->'title') THEN RETURN NULL; END IF;
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            SELECT DISTINCT 'project.updated',recipient,'project',i.project_id,jsonb_build_object('operation','update','task_projection',true)
            FROM items i WHERE i.user_id=recipient AND i.session_id=resource_key AND i.project_id IS NOT NULL;
        RETURN NULL;
    ELSIF TG_TABLE_NAME='agent_nodes' THEN
        IF TG_OP <> 'UPDATE' OR (row_data->'name',row_data->'alias') IS NOT DISTINCT FROM
            (before_row->'name',before_row->'alias') THEN RETURN NULL; END IF;
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            SELECT DISTINCT 'project.updated',recipient,'project',w.project_id,jsonb_build_object('operation','update','task_projection',true)
            FROM workers w WHERE w.user_id=recipient AND w.node_id=resource_key AND w.task_id IS NOT NULL AND w.project_id IS NOT NULL;
        RETURN NULL;
    ELSE
        -- A change in a linked activity or independent collaboration changes the project projection.
        IF row_data->>'task_id' IS NOT NULL OR before_row->>'task_id' IS NOT NULL THEN
            INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            SELECT DISTINCT 'task.updated',recipient,'task',task_id,jsonb_build_object('operation','update','task_projection',true)
            FROM (VALUES (row_data->>'task_id'),(before_row->>'task_id')) AS ids(task_id) WHERE task_id IS NOT NULL;
        ELSIF TG_TABLE_NAME='workers' THEN RETURN NULL; END IF;
    END IF;
    INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        SELECT DISTINCT 'project.updated',recipient,'project',project_id,jsonb_build_object('operation','update','task_projection',true)
        FROM (VALUES (row_data->>'project_id'),(before_row->>'project_id')) AS ids(project_id) WHERE project_id IS NOT NULL;
    RETURN NULL;
END $$;
CREATE TRIGGER task_projection_event AFTER INSERT OR UPDATE OR DELETE ON items
    FOR EACH ROW EXECUTE FUNCTION skiff_task_projection_event();
CREATE TRIGGER task_projection_event AFTER INSERT OR UPDATE OR DELETE ON workers
    FOR EACH ROW EXECUTE FUNCTION skiff_task_projection_event();
CREATE TRIGGER task_projection_event AFTER INSERT OR UPDATE OR DELETE ON bot_collaborations
    FOR EACH ROW EXECUTE FUNCTION skiff_task_projection_event();
CREATE TRIGGER task_projection_event AFTER UPDATE OR DELETE ON bot_sessions
    FOR EACH ROW EXECUTE FUNCTION skiff_task_projection_event();
CREATE TRIGGER task_projection_event AFTER UPDATE ON agent_nodes
    FOR EACH ROW EXECUTE FUNCTION skiff_task_projection_event();

-- Project projection invalidations do not require unrelated member/group data.
CREATE OR REPLACE FUNCTION retain_workspace_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.type <> 'toast' AND NEW.resource_type <> 'transfer' THEN
        INSERT INTO workspace_change_log(event_id,user_id,transaction_id,type,resource_type,resource_id,session_id)
        VALUES(NEW.event_id,NEW.user_id,pg_current_xact_id(),NEW.type,
            CASE WHEN NEW.type='project.updated' AND NEW.payload->>'task_projection'='true' THEN 'task_projection' ELSE NEW.resource_type END,
            NEW.resource_id,NEW.payload->>'session_id');
    END IF;
    RETURN NULL;
END $$;
    UPDATE schema_migrations SET checksum='5ecd78beaf0cd12f5638491e497a61368fa238e86627a6a25cb8fb2bcf228e8f' WHERE version='001_initial.sql';
END $upgrade$;
COMMIT;
