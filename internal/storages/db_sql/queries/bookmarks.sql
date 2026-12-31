-- name: SaveBookmark :exec
INSERT INTO bookmarks (owner, author, operation_id, body, sent_at)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (owner, author, operation_id) DO NOTHING;

-- name: ListBookmarks :many
SELECT id, author, body, sent_at FROM bookmarks
WHERE owner = ? ORDER BY id DESC;

-- name: RemoveBookmark :exec
DELETE FROM bookmarks WHERE owner = ? AND id = ?;
