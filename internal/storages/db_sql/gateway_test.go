package dbsql

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestNodeRejectsUnpreparedDatabaseAndUsesWAL(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	invalid := filepath.Join(dir, "invalid.db")
	if err := os.WriteFile(invalid, []byte("not sqlite"), 0600); err != nil {
		t.Fatal(err)
	}
	if db, err := OpenNode(ctx, invalid); err == nil {
		db.Close()
		t.Fatal("accepted invalid database")
	}
	empty := filepath.Join(dir, "empty.db")
	if err := os.WriteFile(empty, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if db, err := OpenNode(ctx, empty); err == nil {
		db.Close()
		t.Fatal("accepted unmigrated database")
	}
	path := filepath.Join(dir, "ready.db")
	server, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	node, err := OpenNode(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	var mode string
	if err = node.pool.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatal(mode, err)
	}
	var timeout, fk int
	if err = node.pool.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
		t.Fatal(timeout, err)
	}
	if err = node.pool.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Fatal(fk, err)
	}
	if err = node.IntegrityCheck(ctx); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err = raw.ExecContext(ctx, "UPDATE schema_migrations SET dirty=1"); err != nil {
		t.Fatal(err)
	}
	if db, err := OpenNode(ctx, path); err == nil {
		db.Close()
		t.Fatal("accepted dirty schema")
	}
}
