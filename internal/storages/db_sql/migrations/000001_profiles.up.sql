CREATE TABLE profiles (
    login_key TEXT NOT NULL PRIMARY KEY,
    display_name TEXT NOT NULL,
    password_hash BLOB NOT NULL
);
