-- name: IssueLogin :exec
INSERT INTO logins (digest, login_key, expires_at) VALUES (?, ?, ?);

-- name: FindLogin :one
SELECT profiles.display_name, logins.expires_at FROM logins
JOIN profiles USING (login_key)
WHERE logins.digest = ? AND logins.expires_at > ?;

-- name: ForgetLogin :exec
DELETE FROM logins WHERE digest = ?;

-- name: ForgetUser :exec
DELETE FROM logins WHERE login_key = ?;

-- name: ExpireLogins :exec
DELETE FROM logins WHERE expires_at <= ?;
