CREATE TABLE IF NOT EXISTS personal_access_tokens (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	token_hash TEXT NOT NULL UNIQUE,
	token_prefix TEXT NOT NULL,
	admin_enabled BOOLEAN NOT NULL DEFAULT false,
	expires_at TIMESTAMPTZ,
	revoked_at TIMESTAMPTZ,
	last_used_at TIMESTAMPTZ,
	last_used_ip TEXT NOT NULL DEFAULT '',
	last_used_user_agent TEXT NOT NULL DEFAULT '',
	created_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
	created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_personal_access_tokens_user_created
	ON personal_access_tokens(user_id, created_at DESC);
