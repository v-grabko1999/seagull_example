package dbsql

import (
	"context"
	"time"

	"github.com/v-grabko1999/seagull_example/internal/modules/bookmarks"
	"github.com/v-grabko1999/seagull_example/internal/modules/room"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
)

var (
	_ users.Store     = (*DB)(nil)
	_ bookmarks.Store = (*DB)(nil)
	_ room.Store      = (*DB)(nil)
)

func (db *DB) CreateProfile(ctx context.Context, key, name string, hash []byte) (created bool, err error) {
	err = db.WithTx(ctx, func(tx *TxStore) error {
		created, err = tx.Profiles.Create(ctx, key, name, hash)
		return err
	})
	return
}

func (db *DB) FindProfile(ctx context.Context, key string) (name string, hash []byte, ok bool, err error) {
	err = db.Read(ctx, func(tx *TxStore) error {
		name, hash, ok, err = tx.Profiles.Find(ctx, key)
		return err
	})
	return
}

func (db *DB) CreateLogin(ctx context.Context, digest, key string, expires time.Time) error {
	return db.WithTx(ctx, func(tx *TxStore) error {
		return tx.Logins.Create(ctx, digest, key, expires)
	})
}

func (db *DB) FindLogin(ctx context.Context, digest string) (name string, expires time.Time, ok bool, err error) {
	err = db.Read(ctx, func(tx *TxStore) error {
		name, expires, ok, err = tx.Logins.Find(ctx, digest)
		return err
	})
	return
}

func (db *DB) RemoveLogin(ctx context.Context, digest string) error {
	return db.WithTx(ctx, func(tx *TxStore) error { return tx.Logins.Remove(ctx, digest) })
}

func (db *DB) RemoveLogins(ctx context.Context, key string) error {
	return db.WithTx(ctx, func(tx *TxStore) error { return tx.Logins.RemoveAll(ctx, key) })
}

func (db *DB) SaveBookmark(ctx context.Context, owner, operation string, m bookmarks.Bookmark) error {
	return db.WithTx(ctx, func(tx *TxStore) error { return tx.Bookmarks.Save(ctx, owner, operation, m) })
}

func (db *DB) RemoveBookmark(ctx context.Context, owner string, id int) error {
	return db.WithTx(ctx, func(tx *TxStore) error { return tx.Bookmarks.Remove(ctx, owner, id) })
}

func (db *DB) ListBookmarks(ctx context.Context, owner string) (items []bookmarks.Bookmark, err error) {
	err = db.Read(ctx, func(tx *TxStore) error { items, err = tx.Bookmarks.List(ctx, owner); return err })
	return
}
