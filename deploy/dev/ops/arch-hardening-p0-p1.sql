ALTER TABLE bot_sessions ADD COLUMN IF NOT EXISTS active_turn_expires_at timestamptz;
CREATE INDEX IF NOT EXISTS bot_sessions_turn_expiry ON bot_sessions(active_turn_expires_at) WHERE active_turn_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS worker_completion_listener_terminal ON worker_completion_listeners(terminal_at,user_id,worker_id) WHERE terminal_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS bot_memory_save_requests (
    id text PRIMARY KEY,
    user_id text NOT NULL,
    bot_id text NOT NULL,
    session_id text NOT NULL,
    turn_id text NOT NULL,
    source_message_id text NOT NULL,
    action text NOT NULL CHECK (action IN ('remember','update','forget')),
    note text NOT NULL,
    topic text NOT NULL DEFAULT '',
    dedupe_key text NOT NULL,
    evidence_json jsonb NOT NULL,
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','processing','saved','noop','insufficient_evidence','failed')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_retry_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    lease_until timestamptz,
    result_summary text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (user_id,bot_id,source_message_id,action,dedupe_key),
    FOREIGN KEY (user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS bot_memory_save_pending ON bot_memory_save_requests(user_id,bot_id,created_at,id)
    WHERE status IN ('queued','processing');

ALTER TABLE bot_sessions ADD COLUMN IF NOT EXISTS external_session_audience text NOT NULL DEFAULT '';
ALTER TABLE session_messages ADD COLUMN IF NOT EXISTS history_audience text NOT NULL DEFAULT '';
