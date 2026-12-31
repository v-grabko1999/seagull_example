package dbsql

import (
	"context"
	"database/sql"
	"errors"
	"time"

	sqlgen "github.com/v-grabko1999/seagull_example/internal/storages/db_sql/sqlgen"
)

type Logins struct{ q *sqlgen.Queries }

func (l Logins) Create(ctx context.Context, digest, key string, expires time.Time) error {
	if err := l.q.ExpireLogins(ctx, time.Now().Unix()); err != nil {
		return err
	}
	return l.q.IssueLogin(ctx, sqlgen.IssueLoginParams{Digest: digest, LoginKey: key, ExpiresAt: expires.Unix()})
}

func (l Logins) Find(ctx context.Context, digest string) (string, time.Time, bool, error) {
	row, err := l.q.FindLogin(ctx, sqlgen.FindLoginParams{Digest: digest, ExpiresAt: time.Now().Unix()})
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, false, nil
	}
	return row.DisplayName, time.Unix(row.ExpiresAt, 0), err == nil, err
}

func (l Logins) Remove(ctx context.Context, digest string) error { return l.q.ForgetLogin(ctx, digest) }
func (l Logins) RemoveAll(ctx context.Context, key string) error { return l.q.ForgetUser(ctx, key) }
