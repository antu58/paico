-- Run as skiff after stopping writers and taking a verified backup.
BEGIN;
SELECT pg_advisory_xact_lock(4075139);
DO $upgrade$
DECLARE baseline text;
BEGIN
    SELECT checksum INTO STRICT baseline FROM schema_migrations WHERE version='001_initial.sql' FOR UPDATE;
    IF baseline='3b8620c59cfabde0c7415995888271e505b0d7a356d9e759bbe55c4186799659' THEN RETURN; END IF;
    IF baseline<>'34c40c3db79472b8bb7cfdb14f4a445fd4436cb47d71d9210573349a2235fb79' THEN
        RAISE EXCEPTION 'unexpected domain event baseline checksum %', baseline;
    END IF;

    IF current_user <> pg_get_userbyid((SELECT relowner FROM pg_class WHERE oid='domain_event_outbox'::regclass)) THEN
        RAISE EXCEPTION 'run the event platform upgrade as the existing business table owner';
    END IF;
    LOCK TABLE domain_event_outbox,domain_event_inbox IN ACCESS EXCLUSIVE MODE;
    CREATE TEMP TABLE pending_domain_events ON COMMIT DROP AS TABLE domain_event_outbox;
    CREATE TEMP TABLE processed_domain_events ON COMMIT DROP AS TABLE domain_event_inbox;
    DROP TABLE domain_event_outbox,domain_event_inbox;

CREATE TABLE domain_event_outbox (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id text NOT NULL UNIQUE CHECK (message_id<>''),
    subject text NOT NULL CHECK (subject='skiff.events.'||event_type),
    event_type text NOT NULL CHECK (event_type IN ('device.joined','device.online','device.offline','worker.dispatched','worker.waiting_user','worker.succeeded','worker.failed','worker.canceled')),
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    payload jsonb NOT NULL CHECK (jsonb_typeof(payload)='object'),
    created_at timestamptz NOT NULL,
    published_at timestamptz,
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts>=0),
    last_error text,
    next_attempt_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX domain_event_outbox_due ON domain_event_outbox(next_attempt_at,id) WHERE published_at IS NULL;

CREATE TABLE domain_event_inbox (
    consumer text NOT NULL CHECK (consumer<>''),
    message_id text NOT NULL CHECK (message_id<>''),
    subject text NOT NULL CHECK (subject<>''),
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(consumer,message_id)
);

CREATE OR REPLACE FUNCTION skiff_publish_domain_event(event_id text, event_type text, account_id text, event_time timestamptz, event_data jsonb) RETURNS void LANGUAGE sql AS $$
    INSERT INTO domain_event_outbox(message_id,subject,event_type,user_id,payload,created_at)
    VALUES(event_id,'skiff.events.'||event_type,event_type,account_id,event_data,event_time)
    ON CONFLICT(message_id) DO NOTHING
$$;

    INSERT INTO domain_event_outbox(message_id,subject,event_type,user_id,payload,created_at)
    SELECT message_id,subject,type,user_id,data,occurred_at FROM pending_domain_events ORDER BY occurred_at,message_id;
    -- The old receipt carried no subject or timestamp. Preserve the global ID
    -- fence without inventing an original topic or replaying a side effect.
    INSERT INTO domain_event_inbox(consumer,message_id,subject)
    SELECT DISTINCT 'skiff-event-router-domain-events',message_id,'legacy.unknown' FROM processed_domain_events;

    UPDATE schema_migrations SET checksum='3b8620c59cfabde0c7415995888271e505b0d7a356d9e759bbe55c4186799659' WHERE version='001_initial.sql';
END $upgrade$;
COMMIT;
