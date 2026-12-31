CREATE TABLE logins (
    digest TEXT PRIMARY KEY NOT NULL,
    login_key TEXT NOT NULL REFERENCES profiles(login_key) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL
);
CREATE INDEX logins_owner ON logins(login_key);
CREATE INDEX logins_expiry ON logins(expires_at);
