CREATE TABLE IF NOT EXISTS user_lifecycle_outbox (
	id TEXT PRIMARY KEY,
	event_type TEXT NOT NULL CHECK (event_type IN ('user.created', 'user.updated', 'user.disabled', 'user.enabled', 'user.deleted')),
	user_id TEXT NOT NULL,
	subject TEXT NOT NULL,
	issuer TEXT NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	disabled BOOLEAN NOT NULL DEFAULT false,
	occurred_at TIMESTAMPTZ NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	published_at TIMESTAMPTZ,
	attempts INTEGER NOT NULL DEFAULT 0,
	next_attempt_at TIMESTAMPTZ NOT NULL,
	last_error TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_user_lifecycle_outbox_pending
	ON user_lifecycle_outbox(next_attempt_at, created_at)
	WHERE published_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_user_lifecycle_outbox_published
	ON user_lifecycle_outbox(published_at)
	WHERE published_at IS NOT NULL;
