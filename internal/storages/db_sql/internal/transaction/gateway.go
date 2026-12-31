// Package transaction scopes application-defined stores to a single database transaction.
package transaction

import (
	"context"
	"database/sql"
	"errors"
)

type Gateway[S any] struct {
	db   *sql.DB
	bind func(*sql.Tx) S
}

// New borrows the caller's pool. Bind must build every store from the given tx.
func New[S any](db *sql.DB, bind func(*sql.Tx) S) (*Gateway[S], error) {
	if db == nil || bind == nil {
		return nil, errors.New("a database pool and store constructor are required")
	}
	return &Gateway[S]{db: db, bind: bind}, nil
}

func (g *Gateway[S]) WithTx(ctx context.Context, fn func(S) error) error {
	return g.WithOptions(ctx, nil, fn)
}
func (g *Gateway[S]) Read(ctx context.Context, fn func(S) error) error {
	return g.WithOptions(ctx, &sql.TxOptions{ReadOnly: true}, fn)
}

// A callback may not keep its stores after returning. A panic rolls the
// transaction back and propagates to the caller.
func (g *Gateway[S]) WithOptions(ctx context.Context, opts *sql.TxOptions, fn func(S) error) error {
	tx, err := g.db.BeginTx(ctx, opts)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(g.bind(tx)); err != nil {
		return err
	}
	return tx.Commit()
}
