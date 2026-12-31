package users_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull_example/internal/modules/users"
	"github.com/v-grabko1999/seagull_example/internal/storages/db_sql"
)

func TestPersistentUsers(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "profiles.db")
	open := func() *dbsql.DB {
		db, err := dbsql.Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open()
	u := users.New(db)
	if u.CanPost(ctx, "Олена") {
		t.Fatal("unexpected user")
	}
	if err := u.Register(ctx, "Олена", "test-password"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open()
	defer db.Close()
	u = users.New(db)
	if name, err := u.Authenticate(ctx, "олена", "test-password"); err != nil || name != "Олена" || !u.CanPost(ctx, name) {
		t.Fatal(name, err)
	}
	if _, err := u.Authenticate(ctx, "Олена", "wrong"); err == nil {
		t.Fatal("invalid password accepted")
	}
	if err := u.Register(ctx, "ОЛЕНА", "other-password"); err == nil {
		t.Fatal("duplicate profile")
	}
}

func TestExpiredLogin(t *testing.T) {
	ctx := t.Context()
	db, err := dbsql.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	u := users.New(db)
	if err := u.Register(ctx, "Marta", "test-password"); err != nil {
		t.Fatal(err)
	}
	err = db.WithTx(ctx, func(tx *dbsql.TxStore) error {
		return tx.Logins.Create(ctx, "expired", "marta", time.Now().Add(-time.Second))
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := u.Lookup(ctx, "expired"); !errors.Is(err, users.ErrExpired) {
		t.Fatal(err)
	}
}

// Isolate the current posting policy's SQLite read from transport and routing.
func BenchmarkPostingAllowed(b *testing.B) {
	ctx := b.Context()
	db, err := dbsql.Open(ctx, filepath.Join(b.TempDir(), "profiles.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	u := users.New(db)
	if err := u.Register(ctx, "Marta", "test-password"); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if ok, err := u.PostingAllowed(ctx, "Marta"); err != nil || !ok {
			b.Fatal(ok, err)
		}
	}
}
