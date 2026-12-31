CREATE TABLE active_grants (
    id TEXT PRIMARY KEY NOT NULL,
    login_digest TEXT NOT NULL REFERENCES logins(digest) ON DELETE CASCADE,
    session_id TEXT NOT NULL DEFAULT ''
);
CREATE INDEX active_grants_login ON active_grants(login_digest);
CREATE TABLE room_messages (
    id INTEGER PRIMARY KEY,
    author TEXT NOT NULL,
    operation_id TEXT NOT NULL,
    body TEXT NOT NULL,
    sent_at INTEGER NOT NULL,
    UNIQUE(author, operation_id)
);
