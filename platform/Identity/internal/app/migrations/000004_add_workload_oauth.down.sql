DROP TABLE IF EXISTS oauth_client_credentials;
DROP INDEX IF EXISTS idx_clients_workload;
ALTER TABLE clients
	DROP COLUMN IF EXISTS introspection_resources,
	DROP COLUMN IF EXISTS allowed_resources,
	DROP COLUMN IF EXISTS grant_types,
	DROP COLUMN IF EXISTS workload_id;
DROP TABLE IF EXISTS workload_identities;
