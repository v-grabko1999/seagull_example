package dbsql

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull_example/internal/modules/room"
)

func TestCanceledTransactionPreservesCause(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), -time.Second)
	defer cancel()
	for _, tc := range []struct{ input, want error }{
		{nil, nil},
		{sql.ErrTxDone, context.DeadlineExceeded},
		{context.Canceled, context.DeadlineExceeded},
		{sql.ErrConnDone, sql.ErrConnDone},
		{room.ErrOperationConflict, room.ErrOperationConflict},
	} {
		if got := operationError(ctx, tc.input); got != tc.want {
			t.Fatalf("%v: got %v, want %v", tc.input, got, tc.want)
		}
	}
	if got := operationError(t.Context(), sql.ErrTxDone); got != sql.ErrTxDone {
		t.Fatal(got)
	}
}

func TestBusyNeverReplaysTransaction(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "room.db")
	a, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := OpenNode(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	// Exercise SQLite's actual busy handler with a short test-only limit.
	if _, err = b.pool.ExecContext(ctx, "PRAGMA busy_timeout=25"); err != nil {
		t.Fatal(err)
	}
	tx, err := a.pool.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, _, err = b.AddMessage(ctx, "expired", "user", "op", "body"); !errors.Is(err, room.ErrBusy) {
		t.Fatalf("contending write: %v", err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, _, err = b.AddMessage(ctx, "expired", "user", "op", "body"); !errors.Is(err, room.ErrInactiveGrant) {
		t.Fatalf("new write: %v", err)
	}
	if id, err := b.LastMessageID(ctx); err != nil || id != 0 {
		t.Fatal("unexpected write", id, err)
	}
}
