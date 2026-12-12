-- Stop Core writers and take a verified backup before applying.
BEGIN;
SELECT pg_advisory_xact_lock(4075139);
DO $upgrade$
DECLARE baseline text;
BEGIN
    SELECT checksum INTO STRICT baseline FROM schema_migrations WHERE version='001_initial.sql' FOR UPDATE;
    IF baseline='98194561293f48796cf648da65c64ec1a209a6df1fbb455138335c1a551a696d' THEN RETURN; END IF;
    IF baseline<>'6534e953e0c8f795031e1aef0b021ed543c952074a9b13b9665d2128ff80ff7e' THEN
        RAISE EXCEPTION 'unexpected event subscription baseline checksum %', baseline;
    END IF;
-- Owner-managed business event subscriptions and bounded asynchronous delivery.
ALTER TABLE bot_sessions ADD COLUMN title_customized boolean NOT NULL DEFAULT false;
ALTER TABLE agent_nodes ADD COLUMN joined_notified_at timestamptz;
ALTER TABLE bot_collaborations DROP CONSTRAINT bot_collaborations_root_origin_check,
    ADD CONSTRAINT bot_collaborations_root_origin_check CHECK (root_origin IN ('owner_workbench','external_im','external_webhook','schedule','memory_upkeep','business_event'));
ALTER TABLE workers DROP CONSTRAINT workers_root_origin_check,
    ADD CONSTRAINT workers_root_origin_check CHECK (root_origin IN ('owner_workbench','external_im','external_webhook','schedule','memory_upkeep','business_event'));

CREATE TABLE bot_event_subscriptions (
    id text PRIMARY KEY,
    user_id text NOT NULL,
    bot_id text NOT NULL,
    event_type text NOT NULL CHECK (event_type IN ('device.joined','device.offline','device.online')),
    filters jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(filters)='object'),
    instruction text NOT NULL DEFAULT '' CHECK (char_length(instruction)<=4000),
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE
);
CREATE INDEX bot_event_subscriptions_bot_idx ON bot_event_subscriptions(user_id,bot_id);
CREATE INDEX bot_event_subscriptions_match_idx ON bot_event_subscriptions(user_id,event_type) WHERE enabled;

-- The joined bit and event snapshot commit together; the dispatcher removes a
-- snapshot only when its resulting queued conversations have committed.
CREATE TABLE device_event_queue (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    node_id text NOT NULL,
    device_type text NOT NULL,
    event_type text NOT NULL CHECK (event_type IN ('device.joined','device.offline','device.online')),
    payload jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE bot_event_subscription_cooldowns (
    subscription_id text NOT NULL REFERENCES bot_event_subscriptions(id) ON DELETE CASCADE,
    node_id text NOT NULL,
    last_triggered_at timestamptz NOT NULL,
    PRIMARY KEY(subscription_id,node_id)
);

-- Packaged skills may opt into ordinary user mounting. Internal role rules
-- remain hidden; the common skill library exposes opt-in packaged skills.
ALTER TABLE skills ADD COLUMN builtin_mountable boolean NOT NULL DEFAULT false;
CREATE OR REPLACE FUNCTION hide_internal_skill_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.resource_type='skill' AND EXISTS (SELECT 1 FROM skills s WHERE s.id=NEW.resource_id AND s.user_id=NEW.user_id AND s.builtin AND NOT s.builtin_mountable) THEN
        RETURN NULL;
    END IF;
    RETURN NEW;
END $$;

    -- Legacy titles have no manual-rename provenance. Protect all existing
    -- used or edited titles instead of guessing which belonged to the owner.
    UPDATE bot_sessions SET title_customized=true
        WHERE title<>'新会话' OR updated_at IS DISTINCT FROM created_at
            OR EXISTS(SELECT 1 FROM session_messages m WHERE m.session_id=bot_sessions.id);
    UPDATE agent_nodes SET joined_notified_at=COALESCE(created_at,now()) WHERE joined_notified_at IS NULL;
    INSERT INTO bot_event_subscriptions(id,user_id,bot_id,event_type,filters)
        SELECT md5(b.user_id||':'||b.id||':device.joined'),b.user_id,b.id,'device.joined','{"device_types":["desktop"]}'::jsonb
        FROM bots b WHERE b.kind='secretary' AND b.deleted_at IS NULL AND b.deleting_at IS NULL
        AND NOT EXISTS(SELECT 1 FROM bot_event_subscriptions s WHERE s.user_id=b.user_id AND s.bot_id=b.id AND s.event_type='device.joined')
        ON CONFLICT(id) DO NOTHING;
    UPDATE schema_migrations SET checksum='98194561293f48796cf648da65c64ec1a209a6df1fbb455138335c1a551a696d' WHERE version='001_initial.sql';
END $upgrade$;
COMMIT;
