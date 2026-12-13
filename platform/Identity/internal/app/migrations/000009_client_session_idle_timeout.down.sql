-- End explicitly isolated sessions before removing their policy metadata.
UPDATE refresh_tokens SET revoked_at = NOW() WHERE session_idle_timeout_seconds > 0 AND revoked_at IS NULL;
ALTER TABLE refresh_tokens DROP COLUMN session_idle_timeout_seconds;
ALTER TABLE clients DROP COLUMN session_idle_timeout_seconds;
