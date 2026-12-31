package transaction_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/v-grabko1999/seagull_example/internal/storages/db_sql/internal/transaction"
)

func TestTransactions(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("CREATE TABLE events (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	g, err := transaction.New(db, func(tx *sql.Tx) *sql.Tx { return tx })
	if err != nil {
		t.Fatal(err)
	}
	insert := func(tx *sql.Tx) error { _, err := tx.Exec("INSERT INTO events VALUES (1)"); return err }
	ctx := t.Context()
	if err := g.WithTx(ctx, insert); err != nil {
		t.Fatal(err)
	}
	want := errors.New("rollback")
	if err := g.WithTx(ctx, func(tx *sql.Tx) error {
		if err := insert(tx); err != nil {
			t.Fatal(err)
		}
		return want
	}); !errors.Is(err, want) {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if recover() != want {
				t.Fatal("panic not propagated")
			}
		}()
		_ = g.WithTx(ctx, func(tx *sql.Tx) error {
			if err := insert(tx); err != nil {
				t.Fatal(err)
			}
			panic(want)
		})
	}()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := g.WithTx(canceled, insert); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var n int
	if err := g.Read(ctx, func(tx *sql.Tx) error { return tx.QueryRow("SELECT COUNT(*) FROM events").Scan(&n) }); err != nil || n != 1 {
		t.Fatal(err, n)
	}
}
