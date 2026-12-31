package dbsql

import (
	"context"
	"database/sql"
	"errors"

	_ "modernc.org/sqlite"
)

type Counter struct{ pool *sql.DB }

func NewCounter(ctx context.Context) (*Counter, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, "CREATE TABLE totals(n INTEGER NOT NULL); INSERT INTO totals VALUES(0)"); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return &Counter{db}, nil
}

func (c *Counter) Next(ctx context.Context) (n int, err error) {
	err = c.pool.QueryRowContext(ctx, "UPDATE totals SET n=n+1 RETURNING n").Scan(&n)
	return
}

func (c *Counter) Close() error { return c.pool.Close() }
