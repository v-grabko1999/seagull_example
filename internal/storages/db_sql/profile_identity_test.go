package dbsql

import (
	"path/filepath"
	"sync"
	"testing"
)

func TestProfileIdentityMigrationAndStability(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "profiles.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := db.CreateProfile(ctx, "alice", "Alice", []byte("hash")); err != nil || !ok {
		t.Fatalf("create: %v", err)
	}
	if ok, err := db.CreateProfile(ctx, "bob", "Bob", []byte("hash2")); err != nil || !ok {
		t.Fatalf("create: %v", err)
	}
	// Recreate the schema state of an existing version-5 database.
	if _, err = db.pool.ExecContext(ctx, "DROP TABLE profile_identity; UPDATE schema_migrations SET version=5"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if name, hash, ok, err := db.FindProfile(ctx, "alice"); err != nil || !ok || name != "Alice" || string(hash) != "hash" {
		t.Fatalf("profile lost: %q %q %v %v", name, hash, ok, err)
	}
	const n = 8
	ids := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() { defer wg.Done(); ids[i], errs[i] = db.ProfileID(ctx, "ALICE") }()
	}
	wg.Wait()
	for i := range ids {
		if errs[i] != nil || len(ids[i]) != 32 || ids[i] != ids[0] {
			t.Fatalf("identity %d=%q err=%v", i, ids[i], errs[i])
		}
	}
	other, err := db.ProfileID(ctx, "bob")
	if err != nil || other == ids[0] {
		t.Fatalf("different profiles share identity: %q %v", other, err)
	}
	if _, err = db.ProfileID(ctx, "unknown"); err == nil {
		t.Fatal("unknown profile received identity")
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := db.ProfileID(ctx, "alice")
	if err != nil || got != ids[0] {
		t.Fatalf("identity changed on restart: %q %v", got, err)
	}
}
