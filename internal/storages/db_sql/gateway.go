// Package dbsql owns the application schema and transaction-bound stores.
package dbsql

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"

	"github.com/v-grabko1999/seagull_example/internal/storages/db_sql/internal/sqlite"
	"github.com/v-grabko1999/seagull_example/internal/storages/db_sql/internal/transaction"
	sqlgen "github.com/v-grabko1999/seagull_example/internal/storages/db_sql/sqlgen"
)

//go:embed migrations/*.sql
var migrations embed.FS

type DB struct {
	*transaction.Gateway[*TxStore]
	pool *sql.DB
}
type TxStore struct {
	Profiles  Profiles
	Logins    Logins
	Bookmarks Bookmarks
}

func bind(tx *sql.Tx) *TxStore {
	q := sqlgen.New(tx)
	return &TxStore{Profiles: Profiles{q}, Logins: Logins{q}, Bookmarks: Bookmarks{q}}
}

func dsn(path string, node bool) (string, error) {
	if path == ":memory:" && !node {
		return "file::memory:?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate", nil
	}
	if path == "" || path == ":memory:" {
		return "", errors.New("shared SQLite requires a file path")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	u := &url.URL{Scheme: "file", Path: filepath.Clean(path)}
	q := u.Query()
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Set("_txlock", "immediate")
	if node {
		q.Set("mode", "rw")
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}
func Open(ctx context.Context, path string) (*DB, error) {
	name, err := dsn(path, false)
	if err != nil {
		return nil, err
	}
	pool, err := sqlite.Open(ctx, name, migrations)
	if err != nil {
		return nil, err
	}
	db, err := finish(ctx, pool)
	if err != nil {
		return nil, err
	}
	if _, err := pool.ExecContext(ctx, "DELETE FROM active_grants"); err != nil {
		return nil, errors.Join(err, pool.Close())
	}
	return db, nil
}

// OpenNode opens only a pre-existing database migrated by the server.
func OpenNode(ctx context.Context, path string) (*DB, error) {
	name, err := dsn(path, true)
	if err != nil {
		return nil, err
	}
	pool, err := sql.Open("sqlite", name)
	if err != nil {
		return nil, err
	}
	pool.SetMaxOpenConns(1)
	return finish(ctx, pool)
}
func finish(ctx context.Context, pool *sql.DB) (*DB, error) {
	var version int
	var dirty bool
	err := pool.QueryRowContext(ctx, "SELECT version, dirty FROM schema_migrations").Scan(&version, &dirty)
	if err == nil && (version != 6 || dirty) {
		err = fmt.Errorf("incompatible SQLite schema: version %d, dirty %t", version, dirty)
	}
	if err == nil {
		_, err = pool.ExecContext(ctx, "SELECT id, author, operation_id, body, sent_at FROM room_messages LIMIT 0")
	}
	if err == nil {
		_, err = pool.ExecContext(ctx, "SELECT id, login_digest, session_id, valid_until_ms FROM active_grants LIMIT 0")
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("checking SQLite schema: %w", err), pool.Close())
	}
	g, err := transaction.New(pool, bind)
	if err != nil {
		return nil, errors.Join(err, pool.Close())
	}
	return &DB{Gateway: g, pool: pool}, nil
}
func (db *DB) Close() error       { return db.pool.Close() }
func (db *DB) Stats() sql.DBStats { return db.pool.Stats() }
func (db *DB) IntegrityCheck(ctx context.Context) error {
	rows, err := db.pool.QueryContext(ctx, "PRAGMA integrity_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var result string
		if err := rows.Scan(&result); err != nil {
			return err
		}
		if result != "ok" {
			return fmt.Errorf("SQLite integrity_check: %s", result)
		}
	}
	return rows.Err()
}
