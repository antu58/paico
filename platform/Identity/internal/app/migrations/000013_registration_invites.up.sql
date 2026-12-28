-- No row means the deployment's initial registration setting is still in use.
CREATE TABLE registration_policy (
    singleton BOOLEAN PRIMARY KEY DEFAULT true CHECK (singleton),
    registration_mode TEXT NOT NULL CHECK (registration_mode IN ('open','invite_only','admin_only')),
    user_invite_quota INTEGER NOT NULL DEFAULT 0 CHECK (user_invite_quota >= 0),
    updated_at TIMESTAMPTZ NOT NULL,
    updated_by TEXT REFERENCES users(id) ON DELETE SET NULL
);

CREATE TABLE invite_codes (
    id TEXT PRIMARY KEY,
    code TEXT NOT NULL UNIQUE CHECK (code ~ '^[A-HJKM-NP-Z2-9]{8,10}$'),
    creator_type TEXT NOT NULL CHECK (creator_type IN ('admin','user')),
    creator_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    max_uses INTEGER NOT NULL CHECK (max_uses >= 1),
    used_count INTEGER NOT NULL DEFAULT 0 CHECK (used_count >= 0),
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    revoked_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    note TEXT NOT NULL DEFAULT ''
);
-- A revoked personal code still occupies its slot.
CREATE UNIQUE INDEX invite_codes_personal ON invite_codes(creator_user_id) WHERE creator_type='user';
CREATE INDEX invite_codes_created ON invite_codes(created_at DESC, id DESC);

CREATE TABLE invite_code_uses (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    invite_code_id TEXT NOT NULL REFERENCES invite_codes(id),
    creator_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    invited_user_id TEXT UNIQUE REFERENCES users(id) ON DELETE SET NULL,
    used_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX invite_code_uses_by_code ON invite_code_uses(invite_code_id, used_at DESC, id DESC);

CREATE TABLE pending_invite_tickets (
    ticket_hash TEXT PRIMARY KEY,
    login_context JSONB NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX pending_invite_tickets_expiry ON pending_invite_tickets(expires_at);
