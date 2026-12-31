CREATE TABLE profile_identity (
    login_key TEXT PRIMARY KEY NOT NULL REFERENCES profiles(login_key) ON DELETE CASCADE,
    user_id TEXT NOT NULL UNIQUE
);
