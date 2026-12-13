ALTER TABLE refresh_tokens ADD COLUMN browser_session_id TEXT NOT NULL DEFAULT '';
CREATE INDEX refresh_tokens_browser_session_idx ON refresh_tokens(browser_session_id) WHERE browser_session_id <> '';
