CREATE INDEX IF NOT EXISTS idx_external_identities_user_id
	ON external_identities(user_id);

CREATE INDEX IF NOT EXISTS idx_contact_changes_user_id
	ON contact_changes(user_id);

CREATE INDEX IF NOT EXISTS idx_users_created_at_id
	ON users(created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_refresh_tokens_expires_at
	ON refresh_tokens(expires_at);
