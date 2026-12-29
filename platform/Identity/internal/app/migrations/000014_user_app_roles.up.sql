CREATE TABLE user_app_roles (
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    app TEXT NOT NULL CHECK (app <> ''),
    role TEXT NOT NULL CHECK (role IN ('release','model','sales')),
    PRIMARY KEY (user_id, app, role)
);
