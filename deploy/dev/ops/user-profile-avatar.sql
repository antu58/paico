-- Stop all Skiff writers and back up the database before this upgrade.
\set ON_ERROR_STOP on
BEGIN;
SELECT pg_advisory_xact_lock(4075139);
DO $upgrade$
DECLARE baseline text;
BEGIN
    SELECT checksum INTO STRICT baseline FROM schema_migrations WHERE version='001_initial.sql' FOR UPDATE;
    IF baseline = '6534e953e0c8f795031e1aef0b021ed543c952074a9b13b9665d2128ff80ff7e' THEN RETURN; END IF;
    IF baseline <> '5ecd78beaf0cd12f5638491e497a61368fa238e86627a6a25cb8fb2bcf228e8f' THEN
        RAISE EXCEPTION 'unexpected user profile baseline checksum %', baseline;
    END IF;

-- Private, expandable account profile. Storage object identities remain in Core.
CREATE TABLE user_profiles (
    user_id text PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    avatar_file_id text UNIQUE,
    avatar_sha256 text,
    avatar_mime text,
    avatar_updated_at timestamptz,
    avatar_batch_id text,
    avatar_upload_id text,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT user_profiles_avatar_complete CHECK (
        (avatar_file_id IS NULL AND avatar_sha256 IS NULL AND avatar_mime IS NULL AND avatar_updated_at IS NULL AND avatar_batch_id IS NULL AND avatar_upload_id IS NULL)
        OR (avatar_file_id IS NOT NULL AND avatar_sha256 IS NOT NULL AND avatar_mime IS NOT NULL AND avatar_updated_at IS NOT NULL AND avatar_batch_id IS NOT NULL AND avatar_upload_id IS NOT NULL)),
    CONSTRAINT user_profiles_avatar_sha256_check CHECK (avatar_sha256 ~ '^[0-9a-f]{64}$'),
    CONSTRAINT user_profiles_avatar_mime_check CHECK (avatar_mime IN ('image/png','image/jpeg','image/webp')),
    CONSTRAINT user_profiles_avatar_identity_check CHECK (avatar_file_id ~ '^[a-zA-Z0-9_-]{1,128}$' AND avatar_batch_id ~ '^[a-zA-Z0-9_-]{1,128}$' AND avatar_upload_id ~ '^[a-zA-Z0-9_-]{1,128}$')
);

-- A declared upload remains here until its profile reference commits.
-- Retired objects also enter this queue, including on account cascade deletion.
-- No user FK: cleanup must survive deletion of the account itself.
CREATE TABLE user_avatar_cleanup (
    file_id text PRIMARY KEY CHECK (file_id ~ '^[a-zA-Z0-9_-]{1,128}$'),
    user_id text NOT NULL,
    batch_id text NOT NULL CHECK (batch_id ~ '^[a-zA-Z0-9_-]{1,128}$'),
    upload_id text NOT NULL CHECK (upload_id ~ '^[a-zA-Z0-9_-]{1,128}$'),
    sha256 text NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    next_attempt_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX user_avatar_cleanup_user ON user_avatar_cleanup(user_id);
CREATE INDEX user_avatar_cleanup_due ON user_avatar_cleanup(next_attempt_at,file_id);

CREATE FUNCTION skiff_user_profile_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    recipient text;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW IS NOT DISTINCT FROM OLD THEN RETURN NULL; END IF;
    IF TG_OP <> 'INSERT' AND OLD.avatar_file_id IS NOT NULL
       AND (TG_OP = 'DELETE' OR OLD.avatar_file_id IS DISTINCT FROM NEW.avatar_file_id) THEN
        INSERT INTO user_avatar_cleanup(file_id,user_id,batch_id,upload_id,sha256)
        VALUES(OLD.avatar_file_id,OLD.user_id,OLD.avatar_batch_id,OLD.avatar_upload_id,OLD.avatar_sha256)
        ON CONFLICT(file_id) DO NOTHING;
    END IF;
    IF TG_OP = 'DELETE' THEN recipient := OLD.user_id; ELSE recipient := NEW.user_id; END IF;
    INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
    VALUES('profile.updated',recipient,'profile',recipient,jsonb_build_object('operation',lower(TG_OP)));
    RETURN NULL;
END $$;
CREATE TRIGGER user_profile_event AFTER INSERT OR UPDATE OR DELETE ON user_profiles
    FOR EACH ROW EXECUTE FUNCTION skiff_user_profile_event();

    UPDATE schema_migrations SET checksum='6534e953e0c8f795031e1aef0b021ed543c952074a9b13b9665d2128ff80ff7e' WHERE version='001_initial.sql';
END $upgrade$;
COMMIT;
