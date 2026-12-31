package room_test

import (
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	chatroom "github.com/v-grabko1999/seagull_example/internal/modules/room"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
	"github.com/v-grabko1999/seagull_example/internal/storages/db_sql"
)

func setupRoom(t *testing.T) (*chatroom.Room, *dbsql.DB, *users.Users, users.Login, string) {
	t.Helper()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "room.db")
	db, err := dbsql.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	u := users.New(db)
	if err = u.Register(ctx, "a", "password"); err != nil {
		t.Fatal(err)
	}
	login, _, err := u.Issue(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	if err = u.Activate(ctx, "grant", login, "", login.Expires); err != nil {
		t.Fatal(err)
	}
	return chatroom.New(db), db, u, login, path
}
func TestConcurrentRetry(t *testing.T) {
	room, _, _, _, path := setupRoom(t)
	ctx := t.Context()
	second, err := dbsql.OpenNode(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	room2 := chatroom.New(second)
	var created atomic.Int32
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			r := room
			if i%2 == 0 {
				r = room2
			}
			msg, fresh, err := r.Add(ctx, "grant", "a", "id", "text")
			if fresh {
				created.Add(1)
			}
			if msg.ID != 1 || err != nil {
				t.Errorf("Add: %v %v", msg, err)
			}
		})
	}
	wg.Wait()
	if created.Load() != 1 {
		t.Fatalf("created %d", created.Load())
	}
	for i := range 110 {
		if _, _, err := room.Add(ctx, "grant", "a", strconv.Itoa(i), "body"); err != nil {
			t.Fatal(err)
		}
	}
	m, ok, err := room2.Add(ctx, "grant", "a", "id", "text")
	hist, herr := room2.History(ctx)
	if ok || err != nil || m.ID != 1 || herr != nil || len(hist) != 100 {
		t.Fatal(m, ok, err, herr, len(hist))
	}
	if _, _, err = room.Add(ctx, "grant", "a", "id", "different"); err == nil {
		t.Fatal("operation conflict accepted")
	}
	if err = second.IntegrityCheck(ctx); err != nil {
		t.Fatal(err)
	}
}
func TestRevocationAndRestart(t *testing.T) {
	r, _, u, login, path := setupRoom(t)
	ctx := t.Context()
	if _, _, err := r.Add(ctx, "grant", "a", "one", "body"); err != nil {
		t.Fatal(err)
	}
	db, err := dbsql.OpenNode(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if n, err := chatroom.New(db).LastID(ctx); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if err = u.Forget(ctx, login, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err = chatroom.New(db).Add(ctx, "grant", "a", "two", "body"); err != chatroom.ErrInactiveGrant {
		t.Fatal(err)
	}
	if ok, err := u.Active(ctx, "grant", "a"); err != nil || ok {
		t.Fatal(ok, err)
	}
}

func TestConcurrentDistinctAndNodeSchema(t *testing.T) {
	r, _, _, _, path := setupRoom(t)
	ctx := t.Context()
	other, err := dbsql.OpenNode(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	r2 := chatroom.New(other)
	var wg sync.WaitGroup
	for i := range 48 {
		wg.Go(func() {
			room := r
			if i%2 == 0 {
				room = r2
			}
			if _, _, err := room.Add(ctx, "grant", "a", strconv.Itoa(i), "body"); err != nil {
				t.Errorf("write %d: %v", i, err)
			}
		})
	}
	wg.Wait()
	got, err := r.Since(ctx, 0, 100)
	if err != nil || len(got) != 48 {
		t.Fatal(len(got), err)
	}
	for i, m := range got {
		if m.ID != i+1 {
			t.Fatalf("gap at %d: %d", i, m.ID)
		}
	}
	if _, err := dbsql.OpenNode(ctx, filepath.Join(t.TempDir(), "missing.db")); err == nil {
		t.Fatal("node created missing database")
	}
	if _, err := dbsql.OpenNode(ctx, "relative.db"); err == nil {
		t.Fatal("relative path accepted")
	}
}
func TestRestartRevokesSessionsButRetainsHistory(t *testing.T) {
	r, db, _, _, path := setupRoom(t)
	ctx := t.Context()
	if _, _, err := r.Add(ctx, "grant", "a", "one", "body"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := dbsql.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	hist, err := chatroom.New(restarted).History(ctx)
	if err != nil || len(hist) != 1 {
		t.Fatal(hist, err)
	}
	if ok, err := users.New(restarted).Active(ctx, "grant", "a"); err != nil || ok {
		t.Fatal(ok, err)
	}
}
func TestOnlineRevokedAndExcluded(t *testing.T) {
	_, _, u, login, _ := setupRoom(t)
	ctx := t.Context()
	if err := u.Activate(ctx, "one", login, "session-one", login.Expires); err != nil {
		t.Fatal(err)
	}
	if err := u.Activate(ctx, "two", login, "session-two", login.Expires); err != nil {
		t.Fatal(err)
	}
	peers, err := u.Online(ctx, "session-one")
	if err != nil || len(peers) != 1 || peers[0].ID != "session-two" || peers[0].Name != "a" {
		t.Fatal(peers, err)
	}
	if err := u.Forget(ctx, login, true); err != nil {
		t.Fatal(err)
	}
	peers, err = u.Online(ctx, "")
	if err != nil || len(peers) != 0 {
		t.Fatal(peers, err)
	}
}
