// Package postgres implements the example's storage interfaces for the private
// VM test network. Only the lab imports the PostgreSQL driver.
package postgres

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lib/pq"

	"github.com/v-grabko1999/seagull_example/internal/modules/bookmarks"
	"github.com/v-grabko1999/seagull_example/internal/modules/room"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
)

type Store struct {
	db      *sql.DB
	readers []*sql.DB
	next    atomic.Uint64
}

func Open(ctx context.Context, dsn string, replicas ...string) (*Store, error) {
	db, err := pool(ctx, dsn)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	for _, address := range replicas {
		reader, err := pool(ctx, address)
		if err != nil {
			return nil, errors.Join(err, s.Close())
		}
		s.readers = append(s.readers, reader)
		var standby bool
		if err = reader.QueryRowContext(ctx, "SELECT pg_is_in_recovery()").Scan(&standby); err != nil || !standby {
			return nil, errors.Join(errors.New("expected a PostgreSQL hot standby"), err, s.Close())
		}
	}
	return s, nil
}

func pool(ctx context.Context, dsn string) (*sql.DB, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(6)
	db.SetMaxIdleConns(6)
	if err := db.PingContext(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

func (s *Store) PrimaryStats() sql.DBStats { return s.db.Stats() }

func (s *Store) Close() error {
	err := s.db.Close()
	for _, r := range s.readers {
		err = errors.Join(err, r.Close())
	}
	return err
}

func (s *Store) CreateProfile(ctx context.Context, key, name string, hash []byte) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO profiles VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, key, name, hash)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Store) FindProfile(ctx context.Context, key string) (string, []byte, bool, error) {
	var name string
	var hash []byte
	err := s.db.QueryRowContext(ctx, `SELECT display_name,password_hash FROM profiles WHERE login_key=$1`, key).Scan(&name, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, false, nil
	}
	return name, hash, err == nil, err
}

func (s *Store) HasProfile(ctx context.Context, key string) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM profiles WHERE login_key=$1)`, key).Scan(&found)
	return found, err
}

// ProfileID returns a stable opaque identifier after the account is verified.
func (s *Store) ProfileID(ctx context.Context, name string) (string, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	var id string
	err := s.db.QueryRowContext(ctx, `INSERT INTO profile_identity (login_key, user_id)
		VALUES ($1, $2) ON CONFLICT (login_key) DO UPDATE SET login_key = excluded.login_key
		RETURNING user_id`, strings.ToLower(name), hex.EncodeToString(random[:])).Scan(&id)
	return id, err
}

func (s *Store) CreateLogin(ctx context.Context, digest, key string, expiry time.Time) error {
	_, err := s.db.ExecContext(ctx, `WITH expired AS (DELETE FROM logins WHERE expires_at <= extract(epoch FROM now()))
        INSERT INTO logins VALUES ($1,$2,$3)`, digest, key, expiry.Unix())
	return err
}
func (s *Store) FindLogin(ctx context.Context, digest string) (string, time.Time, bool, error) {
	var name string
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT display_name,expires_at FROM logins JOIN profiles USING(login_key)
        WHERE digest=$1 AND expires_at>extract(epoch FROM now())`, digest).Scan(&name, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, false, nil
	}
	return name, time.Unix(at, 0), err == nil, err
}
func (s *Store) RemoveLogin(ctx context.Context, digest string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM logins WHERE digest=$1", digest)
	return err
}
func (s *Store) RemoveLogins(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM logins WHERE login_key=$1", key)
	return err
}

func (s *Store) Activate(ctx context.Context, id, digest, name, sessionID string, expires, until time.Time) error {
	if id == "" || digest == "" || name == "" {
		return users.ErrExpired
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO active_grants(id,login_digest,session_id,valid_until_ms)
        SELECT $1,l.digest,$2,$3 FROM logins l JOIN profiles p USING(login_key)
        WHERE l.digest=$4 AND p.display_name=$5 AND l.expires_at=$6 AND l.expires_at>extract(epoch FROM now())`, id, sessionID, until.UnixMilli(), digest, name, expires.Unix())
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
func (s *Store) Renew(ctx context.Context, ids []string, until time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := s.db.ExecContext(ctx, "UPDATE active_grants SET valid_until_ms=$1 WHERE id=ANY($2)", until.UnixMilli(), pq.Array(ids))
	return err
}
func (s *Store) Deactivate(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM active_grants WHERE id=$1", id)
	return err
}

const active = ` FROM active_grants a JOIN logins l ON l.digest=a.login_digest JOIN profiles p USING(login_key)
    WHERE l.expires_at>extract(epoch FROM now()) AND a.valid_until_ms>1000*extract(epoch FROM now()) `

func (s *Store) Active(ctx context.Context, id, name string) (bool, error) {
	var yes bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1"+active+"AND a.id=$1 AND p.display_name=$2)", id, name).Scan(&yes)
	return yes, err
}
func (s *Store) Online(ctx context.Context, except string) ([]users.OnlinePeer, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT a.session_id,p.display_name"+active+
		"AND a.session_id<>'' AND a.session_id<>$1 ORDER BY p.display_name,a.session_id", except)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []users.OnlinePeer
	for rows.Next() {
		var v users.OnlinePeer
		if err = rows.Scan(&v.ID, &v.Name); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) AddMessage(ctx context.Context, grant, author, op, body string) (room.Message, bool, error) {
	m := room.Message{Author: author, OperationID: op}
	var created bool
	err := s.db.QueryRowContext(ctx, `SELECT * FROM append_message($1,$2,$3,$4)`, grant, author, op, body).Scan(&m.ID, &m.Body, &m.Time, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return room.Message{}, false, room.ErrInactiveGrant
	}
	if err != nil {
		return room.Message{}, false, err
	}
	if err = m.CheckReplay(body); err != nil {
		return room.Message{}, false, err
	}
	return m, created, nil
}
func (s *Store) LastMessageID(ctx context.Context) (int, error) {
	var last int
	err := s.db.QueryRowContext(ctx, "SELECT last_id FROM room_cursor WHERE singleton").Scan(&last)
	return last, err
}
func (s *Store) RoomMessages(ctx context.Context, after, limit int, history bool) ([]room.Message, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("invalid message limit %d", limit)
	}
	// Grants and writes always use the primary. The room only appends
	// consecutive IDs. Capture its high-water mark before reading a page
	// from one replica. Re-read on the primary if replay is behind.
	if len(s.readers) > 0 {
		last, err := s.LastMessageID(ctx)
		if err != nil {
			return nil, err
		}
		if !history && after >= last {
			return nil, nil
		}
		reader := s.readers[(s.next.Add(1)-1)%uint64(len(s.readers))]
		readCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		page, err := readPage(readCtx, reader, after, limit, history)
		cancel()
		if err == nil && current(page, last, after, limit, history) {
			return page, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return readPage(ctx, s.db, after, limit, history)
}

func current(page []room.Message, last, after, limit int, history bool) bool {
	if history {
		return last == 0 || len(page) > 0 && page[len(page)-1].ID >= last
	}
	return len(page) >= min(limit, last-after)
}

func readPage(ctx context.Context, db *sql.DB, after, limit int, history bool) ([]room.Message, error) {
	const columns = "SELECT id,author,operation_id,body,sent_at FROM room_messages"
	query := columns + " WHERE id>$2 ORDER BY id LIMIT $1"
	args := []any{limit, after}
	if history {
		query = "SELECT * FROM (" + columns + " ORDER BY id DESC LIMIT $1) m ORDER BY id"
		args = args[:1]
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []room.Message
	for rows.Next() {
		var m room.Message
		if err = rows.Scan(&m.ID, &m.Author, &m.OperationID, &m.Body, &m.Time); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) SaveBookmark(ctx context.Context, owner, operation string, m bookmarks.Bookmark) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO bookmarks(owner,author,operation_id,body,sent_at)
        VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, owner, m.Author, operation, m.Body, m.Time)
	return err
}
func (s *Store) RemoveBookmark(ctx context.Context, owner string, id int) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM bookmarks WHERE owner=$1 AND id=$2", owner, id)
	return err
}
func (s *Store) ListBookmarks(ctx context.Context, owner string) ([]bookmarks.Bookmark, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,author,body,sent_at FROM bookmarks WHERE owner=$1 ORDER BY id DESC", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bookmarks.Bookmark
	for rows.Next() {
		var item bookmarks.Bookmark
		if err = rows.Scan(&item.ID, &item.Author, &item.Body, &item.Time); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
