ALTER TABLE clients ADD COLUMN allow_account_center_self_service BOOLEAN NOT NULL DEFAULT FALSE
    CHECK (NOT allow_account_center_self_service OR
           (workload_id IS NULL AND jsonb_array_length(introspection_resources) = 0));
