BEGIN;

SELECT pg_advisory_xact_lock(734928106311);

DROP TABLE IF EXISTS push_deliveries;
DROP TABLE IF EXISTS push_messages;
DROP TABLE IF EXISTS push_devices;
DROP TABLE IF EXISTS push_templates;
DROP TABLE IF EXISTS push_app_channels;
DROP TABLE IF EXISTS push_apps;

COMMIT;
