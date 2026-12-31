package service

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	seagull "github.com/v-grabko1999/seagull-rpc"
	dbsql "github.com/v-grabko1999/seagull_example/internal/storages/db_sql"
)

func TestEmbeddedSettingsAndProcessOwnership(t *testing.T) {
	t.Chdir(t.TempDir())
	ctx := t.Context()
	// A missing file cannot silently turn the video worker into
	// a second server or give it a private database.
	worker := NewFactory("video")
	if _, err := worker.Video(ctx); err == nil {
		t.Fatal("worker created database")
	}
	if _, err := os.Stat("seagull.db"); !os.IsNotExist(err) {
		t.Fatalf("unexpected database: %v", err)
	}
	if err := worker.Close(); err != nil {
		t.Fatal(err)
	}
	server := NewFactory("")
	if _, err := server.Accounts(ctx, seagull.ServiceLogger(ctx, "Accounts")); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
	}()
	if server.path != "seagull.db" || server.sessions == nil || server.room != nil {
		t.Fatal("unexpected server initialization")
	}
	worker = NewFactory("chat-video")
	if _, err := worker.Video(ctx); err != nil {
		t.Fatal(err)
	}
	if worker.db == server.db || worker.room != nil || worker.sessions != nil || worker.users == nil {
		t.Fatal("video must have an independent pool and only its own modules")
	}
	db, u := worker.db.(*dbsql.DB), worker.users
	chat, err := worker.Chat(ctx, seagull.ServiceTelemetry(ctx, "Chat"), seagull.ServiceLogger(ctx, "Chat"))
	if err != nil {
		t.Fatal(err)
	}
	if db != worker.db || chat.users != u || chat.room == nil || worker.sessions != nil {
		t.Fatal("chat did not reuse resources")
	}
	if err := worker.Close(); err != nil {
		t.Fatal(err)
	}
	if err := db.IntegrityCheck(ctx); err == nil {
		t.Fatal("worker pool still open")
	}
	if err := server.db.(*dbsql.DB).IntegrityCheck(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestNodeFlagsOverrideSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "application.db")
	server := WithDatabase("", path)
	if _, err := server.Chat(t.Context(), seagull.ServiceTelemetry(t.Context(), "Chat"), seagull.ServiceLogger(t.Context(), "Chat")); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	worker := NewFactory("chat")
	flags := flag.NewFlagSet("chat", flag.ContinueOnError)
	worker.NodeFlags(flags)
	if err := flags.Parse([]string{"-db", path}); err != nil {
		t.Fatal(err)
	}
	if _, err := worker.Chat(t.Context(), seagull.ServiceTelemetry(t.Context(), "Chat"), seagull.ServiceLogger(t.Context(), "Chat")); err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	if worker.path != path || worker.migrate {
		t.Fatal("override changed process role or lost path")
	}
}

func TestInjectedStoreIsOwnedByFactory(t *testing.T) {
	if _, err := WithStore(nil); err == nil {
		t.Fatal("nil store accepted")
	}
	db, err := dbsql.Open(t.Context(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	f, err := WithStore(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Chat(t.Context(), seagull.ServiceTelemetry(t.Context(), "Chat"), seagull.ServiceLogger(t.Context(), "Chat")); err != nil {
		t.Fatal(err)
	}
	if f.db != db || f.sessions != nil {
		t.Fatal("replaced the injected store or constructed unrelated services")
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if err = db.IntegrityCheck(t.Context()); err == nil {
		t.Fatal("factory did not close injected store")
	}
}
