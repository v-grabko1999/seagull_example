package dbsql

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	sqlgen "github.com/v-grabko1999/seagull_example/internal/storages/db_sql/sqlgen"
)

type Profiles struct{ q *sqlgen.Queries }

func (p Profiles) Create(ctx context.Context, key, name string, hash []byte) (bool, error) {
	n, err := p.q.CreateProfile(ctx, sqlgen.CreateProfileParams{LoginKey: key, DisplayName: name, PasswordHash: hash})
	return n == 1, err
}

func (p Profiles) Find(ctx context.Context, key string) (string, []byte, bool, error) {
	row, err := p.q.FindProfile(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, false, nil
	}
	return row.DisplayName, row.PasswordHash, err == nil, err
}

func (p Profiles) Has(ctx context.Context, key string) (bool, error) {
	return p.q.HasProfile(ctx, key)
}

// HasProfile is a single, independent SELECT. SQLite already gives that
// statement a consistent snapshot, so no explicit transaction is needed.
func (db *DB) HasProfile(ctx context.Context, key string) (bool, error) {
	return sqlgen.New(db.pool).HasProfile(ctx, key)
}

// ProfileID returns the persistent opaque identifier for an authenticated profile.
func (db *DB) ProfileID(ctx context.Context, name string) (string, error) {
	var id string
	err := db.pool.QueryRowContext(ctx, `INSERT INTO profile_identity (login_key, user_id)
 VALUES (?, lower(hex(randomblob(16))))
 ON CONFLICT(login_key) DO UPDATE SET login_key = excluded.login_key RETURNING user_id`, strings.ToLower(name)).Scan(&id)
	return id, err
}
