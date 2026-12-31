package desktop

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	rpcclient "github.com/v-grabko1999/seagull-rpc/client"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/clients/apps/wails/internal/client"
	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

func TestWindowActions(t *testing.T) {
	typ := reflect.TypeOf(&Bridge{})
	allowed := []string{"Close", "Enter", "Logout", "ReadVideo", "Refresh", "RemoveBookmark", "Restore", "SaveMessage", "Send", "StartVideo", "StopVideo", "View"}
	if typ.NumMethod() != len(allowed) {
		t.Fatalf("UI exposes %d methods", typ.NumMethod())
	}
	for i, name := range allowed {
		if typ.Method(i).Name != name {
			t.Fatal(typ.Method(i).Name)
		}
	}
	db := filepath.Join(t.TempDir(), "chat.db")
	start := func() (string, func()) {
		h, stop, err := server.New(t.Context(), http.NotFoundHandler(), db)
		if err != nil {
			t.Fatal(err)
		}
		s := httptest.NewServer(h)
		return s.URL, func() {
			s.Close()
			if err := stop(); err != nil {
				t.Fatal(err)
			}
		}
	}
	url, stop := start()
	a := &Bridge{server: testServer(t, url), emit: func(string, any) {}}
	b := &Bridge{server: testServer(t, url), emit: func(string, any) {}}
	defer a.Close()
	defer b.Close()
	if err := a.Send("", "no session"); err == nil {
		t.Fatal("sent without login")
	}
	const pass = "local-test-password"
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(a.Enter(" Marta ", pass, true))
	check(b.Enter("Oleg", pass, true))
	check(a.Refresh())
	peers := a.View().Recipients
	if len(peers) != 1 || peers[0].Name != "Oleg" {
		t.Fatal(peers)
	}
	for i, id := range []string{"", peers[0].ID} {
		check(a.Send(id, " Hello "))
		v := a.View()
		if len(v.Messages) != i+1 {
			t.Fatal(v)
		}
		m := v.Messages[i]
		if !m.Mine || m.Body != "Hello" || m.Author != "Marta" || m.CanSave != (id == "") {
			t.Fatal(m)
		}
		if id == "" {
			check(a.SaveMessage(m.ID))
			check(a.SaveMessage(m.ID))
		} else if a.SaveMessage(m.ID) == nil {
			t.Fatal("saved private message")
		}
		deadline := time.Now().Add(10 * time.Second)
		for len(b.View().Messages) < i+1 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond * 10)
		}
		received := b.View().Messages
		if len(received) != i+1 || received[i].Body != m.Body || received[i].Recipient != m.Recipient || received[i].Mine {
			t.Fatal(received)
		}
	}
	saved := a.View().Saved
	if len(saved) != 1 || saved[0].Body != "Hello" {
		t.Fatal(saved)
	}
	check(b.RemoveBookmark(saved[0].ID))
	if len(b.View().Saved) != 0 {
		t.Fatal("leaked bookmark")
	}
	a.Close()
	b.Close()
	if a.View().Name != "" || len(a.View().Saved) > 0 {
		t.Fatal("session retained")
	}
	stop()
	url, stop = start()
	defer stop()
	a.server = testServer(t, url)
	check(a.Enter("marta", pass, false))
	r := a.View()
	// The shared room survives a restart. Direct messages remain private
	// to the old session and must not reappear in the public history.
	if r.Name != "Marta" || len(r.Messages) != 1 || !reflect.DeepEqual(r.Saved, saved) ||
		r.Messages[0].ID != saved[0].ID || !r.Messages[0].Mine || r.Messages[0].Body != "Hello" || r.Messages[0].Recipient != "" {
		t.Fatal(r)
	}
	check(a.RemoveBookmark(saved[0].ID))
	if len(a.View().Saved) != 0 {
		t.Fatal("bookmark not removed")
	}
	a.Close()
}

func TestWindowRememberLogin(t *testing.T) {
	t.Run("reconnect", func(t *testing.T) { testWindowRememberLogin(t, false) })
	t.Run("reconnect failure", func(t *testing.T) { testWindowRememberLogin(t, true) })
}

func TestWindowRemembersLoginAfterInitialRead(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "chat.db")
	h, _, stop, err := server.Start(t.Context(), http.NotFoundHandler(), dbPath, server.Options{
		Local: true,
		Dir:   filepath.Join(dir, "runtime"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := stop(); err != nil {
			t.Error(err)
		}
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	exec := func(stmt string) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "device.ticket")
	b := &Bridge{device: path, server: testServer(t, srv.URL), emit: func(string, any) {}}
	t.Cleanup(b.Close)

	exec("ALTER TABLE bookmarks RENAME TO unavailable_bookmarks")
	if err := b.Enter("Marta", "test-only-123", true); err == nil || !strings.Contains(err.Error(), "load saved messages") {
		t.Fatalf("login should report the failed initial read, got %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ticket persisted before the initial read completed: %v", err)
	}
	if v := b.View(); v.Name != "" || len(v.Messages) != 0 {
		t.Fatalf("login published an incomplete workspace: %v", v)
	}

	exec("ALTER TABLE unavailable_bookmarks RENAME TO bookmarks")
	if err := b.Enter("Marta", "test-only-123", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("successful login did not save a ticket", err)
	}
	b.Close()
	if v, err := b.Restore(); err != nil || v.Name != "Marta" {
		t.Fatalf("resume after successful login: %v, %v", v, err)
	}
}

func TestWindowLogoutResult(t *testing.T) {
	denied := &rpc.Error{Code: 403, Msg: "Logout refused"}
	for _, tt := range []struct {
		name       string
		err, want  error
		all        bool
		wantClosed bool
	}{
		{name: "deadline", err: context.DeadlineExceeded, want: context.DeadlineExceeded, all: true, wantClosed: true},
		{name: "confirmed reset with remote error", err: errors.Join(denied, rpcclient.ErrReconnect), want: denied, wantClosed: true},
		{name: "remote rejection", err: denied, want: denied},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "device.ticket")
			b := &Bridge{device: path, emit: func(string, any) {}, pendingUser: "Marta", pending: client.Pending{Body: "pending"}}
			if err := b.remember("test-ticket"); err != nil {
				t.Fatal(err)
			}
			b.state.begin(1)
			b.state.change(1, func(v *Workspace) { v.Name = "Marta" })
			b.actions.Lock()
			err := b.finishLogout(tt.all, tt.err)
			b.actions.Unlock()
			if !errors.Is(err, tt.want) {
				t.Fatalf("logout error = %v, want %v", err, tt.want)
			}
			if tt.all && !strings.Contains(err.Error(), "did not confirm sign-out on all devices") {
				t.Fatalf("sign-out uncertainty: %v", err)
			}
			_, statErr := os.Stat(path)
			if tt.wantClosed {
				if b.View().Name != "" || b.pendingUser != "" || b.pending.Body != "" || !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("workspace, pending operation or remembered sign-in retained: %v, %v", b.View(), statErr)
				}
			} else if b.View().Name != "Marta" || b.pendingUser != "Marta" || b.pending.Body != "pending" || statErr != nil {
				t.Fatalf("remote rejection changed current profile: %v, %v", b.View(), statErr)
			}
		})
	}
}

func testWindowRememberLogin(t *testing.T, failReconnect bool) {
	t.Helper()
	dir := t.TempDir()
	h, stop, err := server.New(t.Context(), http.NotFoundHandler(), filepath.Join(dir, "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	var blockRPC, rejectedRPC atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rpc" && blockRPC.Load() {
			rejectedRPC.Store(true)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	path := filepath.Join(dir, "login", "device.ticket")
	window := func() *Bridge {
		return &Bridge{device: path, server: testServer(t, srv.URL), emit: func(string, any) {}}
	}
	b := window()
	if err := b.Enter("Marta", "test-only-123", true); err != nil {
		t.Fatal(err)
	}
	b.Close()
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("credential permissions", err)
	}
	b = window()
	defer b.Close()
	if view, err := b.Restore(); err != nil || view.Name != "Marta" || view.Revision != b.View().Revision {
		t.Fatal("restore", err)
	}
	connected, err := b.link.Current()
	if err != nil {
		t.Fatal(err)
	}
	blockRPC.Store(failReconnect)
	if err := b.Logout(false); err != nil {
		t.Fatal(err)
	}
	if failReconnect && !rejectedRPC.Load() {
		t.Fatal("the server did not receive a replacement connection attempt")
	}
	select {
	case <-connected.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the client remained connected after logout")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("ticket left on disk")
	}
	if view, err := b.Restore(); err != nil || view.Name != "" {
		t.Fatal("restored after logout", err)
	}
}

func testServer(t *testing.T, base string) client.Server {
	t.Helper()
	key, err := testkit.Identity(base)
	if err != nil {
		t.Fatal(err)
	}
	return client.Server{URL: base, Key: key}
}
