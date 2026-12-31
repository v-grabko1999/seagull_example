-- name: CreateProfile :execrows
INSERT INTO profiles (login_key, display_name, password_hash)
VALUES (?, ?, ?) ON CONFLICT (login_key) DO NOTHING;

-- name: FindProfile :one
SELECT display_name, password_hash FROM profiles WHERE login_key = ?;

-- name: HasProfile :one
SELECT EXISTS(SELECT 1 FROM profiles WHERE login_key = ?) AS found;
