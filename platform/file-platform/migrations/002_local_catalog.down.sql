BEGIN;
SELECT pg_advisory_xact_lock(734928105421);
DROP TABLE IF EXISTS file_local_catalog_import;
COMMIT;
