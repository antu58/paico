-- Existing clients and grants retain the deployment's shared browser policy.
ALTER TABLE clients ADD COLUMN session_idle_timeout_seconds INTEGER NOT NULL DEFAULT 0
    CHECK (session_idle_timeout_seconds = 0 OR session_idle_timeout_seconds BETWEEN 60 AND 31536000);
-- A login-time snapshot prevents a later client setting from changing an existing
-- shared SSO group into a long-lived client session.
ALTER TABLE refresh_tokens ADD COLUMN session_idle_timeout_seconds INTEGER NOT NULL DEFAULT 0
    CHECK (session_idle_timeout_seconds = 0 OR session_idle_timeout_seconds BETWEEN 60 AND 31536000);
