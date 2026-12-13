DROP TABLE IF EXISTS signing_keys;

DROP TABLE IF EXISTS admin_audit_logs;

DROP INDEX IF EXISTS idx_login_events_created;
DROP INDEX IF EXISTS idx_login_events_user_created;
DROP TABLE IF EXISTS login_events;

DROP INDEX IF EXISTS idx_refresh_tokens_user_family;
DROP INDEX IF EXISTS idx_refresh_tokens_family;
DROP TABLE IF EXISTS refresh_tokens;

DROP TABLE IF EXISTS external_identities;
DROP TABLE IF EXISTS users;
DROP TABLE IF EXISTS identity_providers;
DROP TABLE IF EXISTS clients;
