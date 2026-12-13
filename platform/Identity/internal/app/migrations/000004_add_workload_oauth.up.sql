CREATE TABLE IF NOT EXISTS workload_identities (
	id TEXT PRIMARY KEY,
	subject TEXT NOT NULL UNIQUE,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	disabled BOOLEAN NOT NULL DEFAULT FALSE,
	created_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);

ALTER TABLE clients
	ADD COLUMN IF NOT EXISTS workload_id TEXT REFERENCES workload_identities(id) ON DELETE RESTRICT,
	ADD COLUMN IF NOT EXISTS grant_types JSONB NOT NULL DEFAULT '["authorization_code","refresh_token","urn:identity:params:oauth:grant-type:personal_access_token"]'::jsonb,
	ADD COLUMN IF NOT EXISTS allowed_resources JSONB NOT NULL DEFAULT '[]'::jsonb,
	ADD COLUMN IF NOT EXISTS introspection_resources JSONB NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE clients
	ADD CONSTRAINT clients_workload_cannot_introspect
	CHECK (workload_id IS NULL OR jsonb_array_length(introspection_resources) = 0),
	ADD CONSTRAINT clients_resource_server_is_dedicated
	CHECK (
		jsonb_array_length(introspection_resources) = 0 OR (
			workload_id IS NULL AND
			jsonb_array_length(grant_types) = 0 AND
			jsonb_array_length(allowed_resources) = 0 AND
			jsonb_array_length(allowed_scopes) = 0 AND
			jsonb_array_length(redirect_uris) = 0
		)
	),
	ADD CONSTRAINT clients_workload_uses_client_credentials
	CHECK (
		workload_id IS NULL OR (
			grant_types = '["client_credentials"]'::jsonb AND
			jsonb_array_length(allowed_resources) > 0
		)
	);

CREATE INDEX IF NOT EXISTS idx_clients_workload ON clients(workload_id) WHERE workload_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS oauth_client_credentials (
	id TEXT PRIMARY KEY,
	client_id TEXT NOT NULL REFERENCES clients(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	secret_hash TEXT NOT NULL,
	secret_prefix TEXT NOT NULL,
	expires_at TIMESTAMPTZ,
	revoked_at TIMESTAMPTZ,
	last_used_at TIMESTAMPTZ,
	last_used_ip TEXT NOT NULL DEFAULT '',
	last_used_user_agent TEXT NOT NULL DEFAULT '',
	created_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
	created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_oauth_client_credentials_client_created
	ON oauth_client_credentials(client_id, created_at DESC);
