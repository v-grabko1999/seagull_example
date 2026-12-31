package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull_example/internal/modules/bookmarks"
	"github.com/v-grabko1999/seagull_example/internal/modules/room"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func open(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("VPSLAB_TEST_DSN")
	if dsn == "" {
		t.Skip("run test/vpslab/test-db.sh")
	}
	if !strings.HasPrefix(dsn, "host=/tmp/vpslab-pg.") {
		t.Fatal("requires a private temporary socket")
	}
	s, err := Open(t.Context(), dsn)
	check(t, err)
	t.Cleanup(func() { check(t, s.Close()) })
	return s
}

func grant(t *testing.T, s *Store, name string) string {
	t.Helper()
	ctx := t.Context()
	created, err := s.CreateProfile(ctx, name, name, []byte("test"))
	check(t, err)
	if !created {
		t.Fatal("unexpected profile")
	}
	expiry := time.Now().Add(time.Hour)
	check(t, s.CreateLogin(ctx, "test-"+name, name, expiry))
	key := "access-" + name
	check(t, s.Activate(ctx, key, "test-"+name, name, "session-"+name, expiry, expiry))
	return key
}

func TestAccess(t *testing.T) {
	a, b := open(t), open(t)
	ctx := t.Context()
	g := grant(t, a, "author")
	if nm, hash, ok, err := b.FindProfile(ctx, "author"); err != nil || !ok || nm != "author" || string(hash) != "test" {
		t.Fatal("profile", err)
	}
	if login, expires, ok, err := b.FindLogin(ctx, "test-author"); err != nil || !ok || login != "author" || !expires.After(time.Now()) {
		t.Fatal("login", err)
	}
	if _, _, err := b.AddMessage(ctx, g, "other", "op", "body"); !errors.Is(err, room.ErrInactiveGrant) {
		t.Fatal(err)
	}
	if err := a.Activate(ctx, "bad", "test-author", "other", "session", time.Now().Add(time.Hour), time.Now().Add(time.Minute)); !errors.Is(err, users.ErrExpired) {
		t.Fatal(err)
	}
	check(t, a.Renew(ctx, []string{g}, time.Now().Add(-time.Minute)))
	if _, _, err := b.AddMessage(ctx, g, "author", "op", "body"); !errors.Is(err, room.ErrInactiveGrant) {
		t.Fatal("expired grant", err)
	}
	check(t, a.Renew(ctx, []string{g}, time.Now().Add(time.Minute)))
	peers, err := b.Online(ctx, "")
	check(t, err)
	if len(peers) != 1 || peers[0].Name != "author" {
		t.Fatal(peers)
	}
	m, created, err := b.AddMessage(ctx, g, "author", "op", "body")
	check(t, err)
	if !created {
		t.Fatal("missing write")
	}
	check(t, a.SaveBookmark(ctx, "author", "op", bookmarks.Bookmark{Body: m.Body, Author: m.Author, Time: m.Time}))
	check(t, a.SaveBookmark(ctx, "author", "op", bookmarks.Bookmark{Body: m.Body, Author: m.Author, Time: m.Time}))
	list, err := b.ListBookmarks(ctx, "author")
	check(t, err)
	if len(list) != 1 {
		t.Fatal(list)
	}
	check(t, b.RemoveBookmark(ctx, "author", list[0].ID))
	list, err = a.ListBookmarks(ctx, "author")
	check(t, err)
	if len(list) != 0 {
		t.Fatal(list)
	}
	check(t, a.RemoveLogin(ctx, "test-author"))
	check(t, a.Renew(ctx, []string{g}, time.Now().Add(time.Hour)))
	if _, _, err = b.AddMessage(ctx, g, "author", "op", "body"); !errors.Is(err, room.ErrInactiveGrant) {
		t.Fatal("replayed after logout", err)
	}
}

func TestConcurrentReplay(t *testing.T) {
	a, b := open(t), open(t)
	g := grant(t, a, "multi")
	ctx := t.Context()
	before, err := a.LastMessageID(ctx)
	check(t, err)
	const attempts = 32
	type result struct {
		value   room.Message
		created bool
		err     error
	}
	results := make(chan result, attempts)
	for i := range attempts {
		go func() {
			m, created, err := []*Store{a, b}[i%2].AddMessage(ctx, g, "multi", "shared-op", "first")
			results <- result{m, created, err}
		}()
	}
	writes := 0
	for range attempts {
		r := <-results
		check(t, r.err)
		if r.value.ID != before+1 {
			t.Fatal("parallel duplicate", r.value)
		}
		if r.created {
			writes++
		}
	}
	if writes != 1 {
		t.Fatal("writes", writes)
	}
	if _, _, err := b.AddMessage(ctx, g, "multi", "shared-op", "second"); !errors.Is(err, room.ErrOperationConflict) {
		t.Fatal(err)
	}
	check(t, a.Deactivate(ctx, g))
}

func TestOrderedCursor(t *testing.T) {
	a, b := open(t), open(t)
	g := grant(t, a, "cursor")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	before, err := a.LastMessageID(ctx)
	check(t, err)
	const count = 96
	var writers sync.WaitGroup
	completed := make(chan error, count)
	for i := range count {
		writers.Go(func() {
			db := []*Store{a, b}[i%2]
			_, _, err := db.AddMessage(ctx, g, "cursor", fmt.Sprintf("ordered-%d", i), "m")
			completed <- err
		})
	}
	for id := before; id < before+count; {
		batch, err := b.RoomMessages(ctx, id, 7, false)
		check(t, err)
		for _, m := range batch {
			if m.ID != id+1 {
				t.Fatalf("cursor jumped from %d to %d", id, m.ID)
			}
			id = m.ID
		}
	}
	writers.Wait()
	for range count {
		check(t, <-completed)
	}
	rows, err := a.RoomMessages(ctx, 0, 12, true)
	check(t, err)
	if len(rows) != 12 || rows[0].ID != before+count-11 || rows[11].ID != before+count {
		t.Fatal(rows)
	}
	check(t, b.RemoveLogins(ctx, "cursor"))
}

func TestWaitForCommitAndRevoke(t *testing.T) {
	a, b := open(t), open(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	g := grant(t, a, "delayed")
	tx, err := a.db.BeginTx(ctx, nil)
	check(t, err)
	defer tx.Rollback()
	var id int
	check(t, tx.QueryRowContext(ctx, `SELECT message_id FROM append_message($1,'delayed','blocked','value')`, g).Scan(&id))
	n, err := b.LastMessageID(ctx)
	check(t, err)
	if id != n+1 {
		t.Fatal("uncommitted row seen")
	}
	done := make(chan error, 1)
	go func() { done <- b.Deactivate(ctx, g) }()
	select {
	case err := <-done:
		t.Fatal("revocation passed open write", err)
	case <-time.After(50 * time.Millisecond):
	}
	check(t, tx.Rollback())
	check(t, <-done)
	if _, _, err = b.AddMessage(ctx, g, "delayed", "blocked", "value"); !errors.Is(err, room.ErrInactiveGrant) {
		t.Fatal(err)
	}
	last, err := a.LastMessageID(ctx)
	check(t, err)
	if last != n {
		t.Fatal("cursor moved on rollback")
	}
}

func TestReplicaPage(t *testing.T) {
	page := []room.Message{{ID: 10}, {ID: 11}}
	for _, tc := range []struct {
		last, after, limit int
		history, ok        bool
	}{
		{11, 0, 100, true, true}, {12, 0, 100, true, false}, {10, 0, 100, true, true},
		{11, 9, 8, false, true}, {12, 9, 8, false, false}, {99, 9, 2, false, true},
	} {
		if current(page, tc.last, tc.after, tc.limit, tc.history) != tc.ok {
			t.Fatal(tc)
		}
	}
}
func TestRejectPrimaryAsReplica(t *testing.T) {
	s := open(t)
	dsn := os.Getenv("VPSLAB_TEST_DSN")
	if bad, err := Open(t.Context(), dsn, dsn); err == nil {
		bad.Close()
		t.Fatal("primary accepted as a standby")
	}
	if _, err := s.RoomMessages(t.Context(), 0, 0, true); err == nil {
		t.Fatal("accepted empty page size")
	}
}

func TestProfileIdentityMigrationAndStability(t *testing.T) {
	s := open(t)
	ctx := t.Context()
	created, err := s.CreateProfile(ctx, "identity-user", "Identity-User", []byte("old-hash"))
	check(t, err)
	if !created {
		t.Fatal("profile already existed")
	}
	// The test database is isolated by test-db.sh. Recreate its pre-migration
	// state and apply the same script an existing lab database uses.
	_, err = s.db.ExecContext(ctx, "DROP TABLE profile_identity")
	check(t, err)
	migration, err := os.ReadFile("identity_migration.sql")
	check(t, err)
	_, err = s.db.ExecContext(ctx, string(migration))
	check(t, err)
	name, hash, ok, err := s.FindProfile(ctx, "identity-user")
	check(t, err)
	if !ok || name != "Identity-User" || string(hash) != "old-hash" {
		t.Fatal("migration changed existing profile")
	}
	const count = 12
	ids := make(chan string, count)
	errs := make(chan error, count)
	var wg sync.WaitGroup
	for range count {
		wg.Go(func() { id, err := s.ProfileID(ctx, "Identity-User"); ids <- id; errs <- err })
	}
	wg.Wait()
	var first string
	for range count {
		check(t, <-errs)
		id := <-ids
		if first == "" {
			first = id
		}
		if id != first || len(id) != 32 {
			t.Fatal("identity changed during concurrent lookup")
		}
	}
	other, err := Open(ctx, os.Getenv("VPSLAB_TEST_DSN"))
	check(t, err)
	defer other.Close()
	reopened, err := other.ProfileID(ctx, "identity-user")
	check(t, err)
	if reopened != first {
		t.Fatal("identity changed after reconnect")
	}
	if _, err := s.ProfileID(ctx, "missing-user"); err == nil {
		t.Fatal("missing profile accepted")
	}
}
