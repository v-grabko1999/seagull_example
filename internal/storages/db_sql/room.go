package dbsql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/v-grabko1999/seagull_example/internal/modules/room"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// database/sql can roll back a canceled transaction before Commit (or the
// next statement) observes the cancellation. Preserve a successful commit
// and unrelated failures even if the deadline subsequently expires.
func operationError(ctx context.Context, err error) error {
	if err == nil || ctx.Err() == nil {
		return err
	}
	var driver *sqlite.Error
	if errors.Is(err, sql.ErrTxDone) || errors.Is(err, context.Canceled) ||
		(errors.As(err, &driver) && driver.Code()&255 == sqlite3.SQLITE_INTERRUPT) {
		return ctx.Err()
	}
	return err
}

func (db *DB) Activate(ctx context.Context, id, digest, name, sessionID string, expires, until time.Time) error {
	if id == "" || digest == "" || name == "" {
		return users.ErrExpired
	}
	res, err := db.pool.ExecContext(ctx, `INSERT INTO active_grants(id,login_digest,session_id,valid_until_ms)
 SELECT ?, l.digest, ?, ? FROM logins l JOIN profiles p ON p.login_key=l.login_key
 WHERE l.digest=? AND p.display_name=? AND l.expires_at=? AND l.expires_at>?`, id, sessionID, until.UnixMilli(), digest, name, expires.Unix(), time.Now().Unix())
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return users.ErrExpired
	}
	return nil
}

// Renew extends only the opaque grant IDs observed on the live gateway.
// A delayed UPDATE can never recreate a grant deleted by logout or disconnect.
// The cutoff is selected before waiting for SQLite's write lock.
func (db *DB) Renew(ctx context.Context, ids []string, until time.Time) error {
	const batch = 500
	for len(ids) > 0 {
		n := min(batch, len(ids))
		args := make([]any, n+1)
		args[0] = until.UnixMilli()
		for j, key := range ids[:n] {
			args[j+1] = key
		}
		if _, err := db.pool.ExecContext(ctx, "UPDATE active_grants SET valid_until_ms=? WHERE id IN (?"+strings.Repeat(",?", n-1)+")", args...); err != nil {
			return err
		}
		ids = ids[n:]
	}
	return nil
}
func (db *DB) Deactivate(ctx context.Context, id string) error {
	_, err := db.pool.ExecContext(ctx, "DELETE FROM active_grants WHERE id=?", id)
	return err
}
func (db *DB) Active(ctx context.Context, id, name string) (bool, error) {
	var found bool
	err := db.pool.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM active_grants a JOIN logins l ON l.digest=a.login_digest JOIN profiles p ON p.login_key=l.login_key WHERE a.id=? AND p.display_name=? AND l.expires_at>? AND a.valid_until_ms>?)`, id, name, time.Now().Unix(), time.Now().UnixMilli()).Scan(&found)
	return found, operationError(ctx, err)
}
func (db *DB) AddMessage(ctx context.Context, grantID, author, operation, body string) (result room.Message, created bool, err error) {
	defer func() { err = operationError(ctx, err) }()
	tx, err := db.pool.BeginTx(ctx, nil)
	if err != nil {
		var driver *sqlite.Error
		if errors.As(err, &driver) && driver.Code()&255 == sqlite3.SQLITE_BUSY {
			if ctx.Err() != nil {
				return room.Message{}, false, ctx.Err()
			}
			return room.Message{}, false, fmt.Errorf("%w: %w", room.ErrBusy, err)
		}
		return room.Message{}, false, err
	}
	defer tx.Rollback()
	var ok bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM active_grants a JOIN logins l ON l.digest=a.login_digest JOIN profiles p ON p.login_key=l.login_key WHERE a.id=? AND p.display_name=? AND l.expires_at>? AND a.valid_until_ms>?)`, grantID, author, time.Now().Unix(), time.Now().UnixMilli()).Scan(&ok)
	if err != nil {
		return room.Message{}, false, err
	}
	if !ok {
		return room.Message{}, false, room.ErrInactiveGrant
	}
	m := room.Message{}
	err = tx.QueryRowContext(ctx, `SELECT id,author,operation_id,body,sent_at FROM room_messages WHERE author=? AND operation_id=?`, author, operation).Scan(&m.ID, &m.Author, &m.OperationID, &m.Body, &m.Time)
	if err == nil {
		if err := m.CheckReplay(body); err != nil {
			return room.Message{}, false, err
		}
		if err = tx.Commit(); err != nil {
			return room.Message{}, false, err
		}
		return m, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return room.Message{}, false, err
	}
	m = room.Message{Author: author, OperationID: operation, Body: body, Time: time.Now().UnixMilli()}
	res, err := tx.ExecContext(ctx, `INSERT INTO room_messages(author,operation_id,body,sent_at) VALUES(?,?,?,?)`, author, operation, body, m.Time)
	if err != nil {
		return room.Message{}, false, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return room.Message{}, false, err
	}
	m.ID = int(id)
	if err = tx.Commit(); err != nil {
		return room.Message{}, false, err
	}
	return m, true, nil
}
func (db *DB) RoomMessages(ctx context.Context, after, limit int, history bool) ([]room.Message, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("invalid message limit %d", limit)
	}
	query := `SELECT id,author,operation_id,body,sent_at FROM room_messages WHERE id>? ORDER BY id LIMIT ?`
	args := []any{after, limit}
	if history {
		query = `SELECT id,author,operation_id,body,sent_at FROM (SELECT id,author,operation_id,body,sent_at FROM room_messages ORDER BY id DESC LIMIT ?) ORDER BY id`
		args = []any{limit}
	}
	rows, err := db.pool.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []room.Message{}
	for rows.Next() {
		var m room.Message
		if err = rows.Scan(&m.ID, &m.Author, &m.OperationID, &m.Body, &m.Time); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
func (db *DB) LastMessageID(ctx context.Context) (int, error) {
	var n int
	err := db.pool.QueryRowContext(ctx, "SELECT COALESCE(MAX(id),0) FROM room_messages").Scan(&n)
	return n, err
}

// Online lists connected, unexpired grants using public session identifiers only.

func (db *DB) Online(ctx context.Context, exceptSessionID string) ([]users.OnlinePeer, error) {
	rows, err := db.pool.QueryContext(ctx, `SELECT a.session_id,p.display_name FROM active_grants a JOIN logins l ON l.digest=a.login_digest JOIN profiles p ON p.login_key=l.login_key WHERE a.session_id<>'' AND a.session_id<>? AND l.expires_at>? AND a.valid_until_ms>? ORDER BY p.display_name,a.session_id`, exceptSessionID, time.Now().Unix(), time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []users.OnlinePeer{}
	for rows.Next() {
		var p users.OnlinePeer
		if err := rows.Scan(&p.ID, &p.Name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
