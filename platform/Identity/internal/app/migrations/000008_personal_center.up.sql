CREATE TABLE user_avatars (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    image_data TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE contact_changes (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    family_id TEXT NOT NULL,
    action TEXT NOT NULL CHECK (action IN ('bind','unbind')),
    contact_type TEXT NOT NULL CHECK (contact_type IN ('email','phone')),
    contact_snapshot TEXT NOT NULL,
    existing_identifier TEXT NOT NULL,
    target_identifier TEXT NOT NULL DEFAULT '',
    stage TEXT NOT NULL CHECK (stage IN ('existing','verified','target')),
    code_hash TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    code_expires_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX contact_changes_expiry ON contact_changes(expires_at);
