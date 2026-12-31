// Package sqlite opens an application-owned SQLite pool and migrates it before use.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	driver "github.com/golang-migrate/migrate/v4/database/sqlite"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	_ "modernc.org/sqlite"
)

// migrate's SQLite driver closes its *sql.DB in Close. The application
// owns this pool and needs it after the migration runner is closed.
type borrowed struct{ database.Driver }

func (borrowed) Close() error { return nil }

func Open(ctx context.Context, path string, migrations fs.FS) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// One writer, and a single shared database even for :memory:.
	db.SetMaxOpenConns(1)
	if err = apply(ctx, db, migrations); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

func apply(ctx context.Context, db *sql.DB, files fs.FS) error {
	if err := db.PingContext(ctx); err != nil {
		return err
	}
	src, err := iofs.New(files, "migrations")
	if err != nil {
		return err
	}
	drv, err := driver.WithInstance(db, &driver.Config{})
	if err != nil {
		return errors.Join(err, src.Close())
	}
	runner, err := migrate.NewWithInstance("iofs", src, "sqlite", borrowed{drv})
	if err != nil {
		return errors.Join(err, src.Close())
	}
	err = runner.Up()
	if errors.Is(err, migrate.ErrNoChange) {
		err = nil
	}
	sourceErr, dbErr := runner.Close()
	if err = errors.Join(err, sourceErr, dbErr, ctx.Err()); err != nil {
		return fmt.Errorf("SQLite migration: %w", err)
	}
	return nil
}
