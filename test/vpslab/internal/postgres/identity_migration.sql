-- Add opaque identities to an existing lab database without changing profiles.
CREATE TABLE IF NOT EXISTS profile_identity (
    login_key text PRIMARY KEY REFERENCES profiles(login_key) ON DELETE CASCADE,
    user_id text NOT NULL UNIQUE
);
