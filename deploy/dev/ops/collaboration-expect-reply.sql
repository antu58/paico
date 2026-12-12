-- Run as the business table owner after stopping writers and verifying the backup.
BEGIN;
SELECT pg_advisory_xact_lock(4075139);
DO $upgrade$
DECLARE baseline text;
BEGIN
    SELECT checksum INTO STRICT baseline FROM schema_migrations WHERE version='001_initial.sql' FOR UPDATE;
    IF EXISTS (SELECT 1 FROM schema_migrations WHERE version<>'001_initial.sql') THEN
        RAISE EXCEPTION 'unexpected migration history for the single-baseline upgrade';
    END IF;
    IF baseline='57913caceff3fe8cc6bcc298899c19f8c660d9c091b95d6c067a92c7973ecfbb' THEN RETURN; END IF;
    IF baseline<>'0c5f87e847d5f9d843f65ffd86e01603e86ecc0ae244ee80a2719817588e981e' THEN
        RAISE EXCEPTION 'unexpected baseline checksum %', baseline;
    END IF;

-- One-way requests still project the card and occupy the receiving session.
ALTER TABLE bot_collaborations ADD COLUMN IF NOT EXISTS expect_reply boolean NOT NULL DEFAULT true;

CREATE OR REPLACE FUNCTION skiff_session_pending(session_key text) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS (
   SELECT 1 FROM bot_sessions s WHERE s.id=session_key AND
     (EXISTS (SELECT 1 FROM bot_collaborations c WHERE c.user_id=s.user_id AND c.origin_session_id=s.id AND c.expect_reply AND c.status='waiting_user')
      OR s.bootstrap_state IS NOT NULL OR s.execution_state IS NOT NULL OR s.group_state IS NOT NULL OR s.project_relation_state IS NOT NULL OR s.workspace_action_state IS NOT NULL
      OR EXISTS (SELECT 1 FROM workers w WHERE w.user_id=s.user_id AND w.session_id=s.id AND w.status='waiting_user')
      OR EXISTS (SELECT 1 FROM session_messages m WHERE m.session_id=s.id AND m.question_card->>'kind'='worker-decision' AND m.card_status IS NULL)
      OR EXISTS (SELECT 1 FROM session_messages m JOIN items i ON i.user_id=s.user_id AND i.id=m.item_id
                 WHERE m.session_id=s.id AND i.status IN ('needs-you','blocked')))
 );
$$;

CREATE OR REPLACE FUNCTION skiff_shared_collaboration_attention(owner_id text, order_id text) RETURNS void LANGUAGE sql AS $$
    WITH attention AS (
        SELECT EXISTS(SELECT 1 FROM workers WHERE user_id=owner_id AND collaboration_id=order_id AND status='waiting_user')
            OR EXISTS(SELECT 1 FROM bot_collaborations WHERE user_id=owner_id AND parent_id=order_id AND expect_reply AND status='waiting_user') AS waiting
    )
    UPDATE bot_collaborations c SET status=CASE WHEN attention.waiting THEN 'waiting_user' ELSE 'running' END,updated_at=clock_timestamp()
      FROM bot_sessions s,attention
     WHERE c.user_id=owner_id AND c.id=order_id AND (s.user_id,s.id)=(c.user_id,c.target_session_id)
       AND s.collaboration_id IS DISTINCT FROM c.id AND c.status IN ('running','waiting_user')
       AND (c.status='waiting_user') IS DISTINCT FROM attention.waiting
$$;

-- Interrupt/cancel can persist running even without a foreground lease.
-- Release it when the last collaboration holding that session leaves.
CREATE FUNCTION skiff_release_collaboration_session(owner_id text, session_key text) RETURNS void LANGUAGE sql AS $$
    UPDATE bot_sessions s SET status='idle',updated_at=clock_timestamp()
    WHERE s.user_id=owner_id AND s.id=session_key AND s.status='running' AND s.active_turn_id IS NULL
      AND NOT EXISTS(SELECT 1 FROM workers w WHERE w.user_id=s.user_id AND w.session_id=s.id
                     AND w.status IN ('queued','running','waiting_user'))
      AND NOT EXISTS(SELECT 1 FROM bot_collaborations c WHERE c.user_id=s.user_id
                     AND (c.target_session_id=s.id OR (c.origin_session_id=s.id AND c.expect_reply))
                     AND c.status IN ('queued','running','waiting_user'));
$$;

CREATE OR REPLACE FUNCTION skiff_collaboration_sync() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    receipt boolean;
    origin_waiting boolean := false;
    was_origin_waiting boolean := false;
    was_active boolean := false;
    active boolean;
    card jsonb;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        was_active := OLD.status IN ('queued','running','waiting_user');
        was_origin_waiting := OLD.expect_reply AND OLD.status='waiting_user';
    END IF;
    IF TG_OP='DELETE' THEN
        DELETE FROM session_messages WHERE session_id=OLD.origin_session_id AND id=OLD.origin_message_id;
        IF was_origin_waiting THEN
            IF OLD.parent_id IS NOT NULL THEN PERFORM skiff_shared_collaboration_attention(OLD.user_id,OLD.parent_id); END IF;
            UPDATE bot_sessions SET needs_you=skiff_session_pending(id) WHERE id=OLD.origin_session_id AND user_id=OLD.user_id;
        END IF;
        IF was_active THEN
            IF OLD.expect_reply THEN PERFORM skiff_release_collaboration_session(OLD.user_id,OLD.origin_session_id); END IF;
            PERFORM skiff_release_collaboration_session(OLD.user_id,OLD.target_session_id);
            INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            VALUES('session.updated',OLD.user_id,'session',OLD.target_session_id,jsonb_build_object('bot_id',OLD.to_bot_id,'operation','update'));
        END IF;
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        VALUES('collaboration.updated',OLD.user_id,'collaboration',OLD.id,
            jsonb_build_object('operation','delete','session_id',OLD.origin_session_id,'expect_reply',OLD.expect_reply));
        RETURN OLD;
    END IF;
    IF TG_OP='UPDATE' AND (to_jsonb(NEW)-'fallback_summary')=(to_jsonb(OLD)-'fallback_summary') THEN RETURN NEW; END IF;
    card := jsonb_build_object('kind','bot-collaboration','collaboration',jsonb_build_object(
        'id',NEW.id,'kind',NEW.kind,'from_bot_id',NEW.from_bot_id,'to_bot_id',NEW.to_bot_id,
        'origin_session_id',NEW.origin_session_id,'target_session_id',NEW.target_session_id,'project_id',NEW.project_id,
        'title',NEW.title,'status',NEW.status,'progress_note',NEW.progress_note,'result_summary',NEW.result_summary,
        'error_message',NEW.error_message,'expect_reply',NEW.expect_reply));
    UPDATE session_messages SET question_card=card
      WHERE id=NEW.origin_message_id AND session_id=NEW.origin_session_id AND question_card IS DISTINCT FROM card;
    active := NEW.status IN ('queued','running','waiting_user');
    origin_waiting := NEW.expect_reply AND NEW.status='waiting_user';
    receipt := NEW.expect_reply AND NEW.status IN ('completed','failed') AND (TG_OP='INSERT' OR OLD.status<>NEW.status);
    IF receipt OR TG_OP='INSERT' OR origin_waiting<>was_origin_waiting THEN
        UPDATE bot_sessions SET needs_you=CASE
              WHEN origin_waiting THEN true
              WHEN was_origin_waiting THEN skiff_session_pending(id)
              ELSE needs_you END,
            unread_count=unread_count+receipt::int, has_unread=has_unread OR receipt,
            last_message_at=CASE WHEN receipt OR TG_OP='INSERT' THEN clock_timestamp() ELSE last_message_at END,
            last_message_preview=CASE WHEN receipt THEN left(COALESCE(NULLIF(NEW.result_summary,''),NEW.title),160)
                WHEN TG_OP='INSERT' THEN left(NEW.title,160) ELSE last_message_preview END, updated_at=clock_timestamp()
          WHERE user_id=NEW.user_id AND id=NEW.origin_session_id;
    END IF;
    IF NEW.parent_id IS NOT NULL AND origin_waiting<>was_origin_waiting THEN
        PERFORM skiff_shared_collaboration_attention(NEW.user_id,NEW.parent_id);
    END IF;
    IF was_active AND OLD.expect_reply AND NOT (active AND NEW.expect_reply) THEN
        PERFORM skiff_release_collaboration_session(NEW.user_id,NEW.origin_session_id);
    END IF;
    IF active<>was_active THEN
        IF NOT active THEN PERFORM skiff_release_collaboration_session(NEW.user_id,NEW.target_session_id); END IF;
        -- The target projection changes independently of the origin card.
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        VALUES('session.updated',NEW.user_id,'session',NEW.target_session_id,jsonb_build_object('bot_id',NEW.to_bot_id,'operation','update'));
    END IF;
    INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
    VALUES('collaboration.updated',NEW.user_id,'collaboration',NEW.id,
        jsonb_build_object('operation',lower(TG_OP),'session_id',NEW.origin_session_id,'expect_reply',NEW.expect_reply));
    RETURN NEW;
END $$;

    UPDATE schema_migrations SET checksum='57913caceff3fe8cc6bcc298899c19f8c660d9c091b95d6c067a92c7973ecfbb' WHERE version='001_initial.sql';
END $upgrade$;
COMMIT;
