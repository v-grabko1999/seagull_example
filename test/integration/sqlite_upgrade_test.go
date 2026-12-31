package integration

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

// SEAGULL_PREVIOUS_PROJECT builds a matching client/server pair even when
// the protocol changed. A binary alone requires the same wire protocol.
func TestSQLiteUpgrade(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profiles.db")
	running := func() (string, func()) {
		h, stop, err := server.New(t.Context(), nil, path)
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(h)
		return srv.URL, func() {
			srv.Close()
			if err := stop(); err != nil {
				t.Error(err)
			}
		}
	}
	dial := func(url string) *testkit.Client {
		c, err := testkit.Dial(url, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	const name = "Daryna"
	const pass = "test-password"
	const body = "History before the upgrade"
	var ticket string
	var saved contracts.Message
	func() {
		var url string
		var stop func()
		old := os.Getenv("SEAGULL_PREVIOUS_SERVER")
		if project := os.Getenv("SEAGULL_PREVIOUS_PROJECT"); project != "" {
			if old != "" {
				t.Fatal("set only one of SEAGULL_PREVIOUS_PROJECT and SEAGULL_PREVIOUS_SERVER")
			}
			ticket, saved = seedPreviousProject(t, project, dir, path, name, pass, body)
			return
		}
		if old != "" {
			url, stop = previousServer(t, old, dir, path)
		} else {
			url, stop = running()
		}
		defer stop()
		c := dial(url)
		defer c.Close()
		p, err := c.Enter(name, pass, true)
		if err != nil || p.Ticket == "" {
			t.Fatal("register", err)
		}
		ticket = p.Ticket
		event, err := c.Post(body)
		if err != nil {
			t.Fatal(err)
		}
		saved = event.Message
		if err := c.Bookmarks().Save(&contracts.BookmarksSaveRequest{MessageID: saved.ID}, &contracts.BookmarksSaveResponse{}); err != nil {
			t.Fatal(err)
		}
	}()
	func() {
		url, stop := running()
		defer stop()
		c := dial(url)
		defer c.Close()
		profile, err := c.Resume(ticket)
		if err != nil || profile.Name != name {
			t.Fatal("ticket", err)
		}
		replay, err := c.PostWithID(body, saved.OperationID)
		if err != nil || replay.Message != saved {
			t.Fatal("receipt", err)
		}
		if _, err := c.PostWithID("Different text", saved.OperationID); err == nil {
			t.Fatal("accepted a conflicting replay")
		}
		var h contracts.History
		if err := c.Chat().History(&contracts.HistoryRequest{}, &h); err != nil || len(h.Messages) != 1 || h.Messages[0] != saved {
			t.Fatal("history", err)
		}
		var list contracts.BookmarksListResponse
		if err := c.Bookmarks().List(&contracts.BookmarksListRequest{}, &list); err != nil || len(list.Items) != 1 || list.Items[0].Body != body || list.Items[0].Author != name {
			t.Fatal("bookmarks", err)
		}
		fresh := dial(url)
		defer fresh.Close()
		if _, err := fresh.Enter(name, pass, false); err != nil {
			t.Fatal("password", err)
		}
		if _, err := fresh.Post("After the upgrade"); err != nil {
			t.Fatal("append", err)
		}
	}()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var status string
	if err := db.QueryRowContext(t.Context(), "PRAGMA integrity_check").Scan(&status); err != nil || status != "ok" {
		t.Fatal("integrity", status, err)
	}
}

// Use only a trusted checkout. Build its server and a tiny producer against
// its own dependencies without modifying the checkout or sharing credentials.
func seedPreviousProject(t *testing.T, project, dir, path, name, password, body string) (string, contracts.Message) {
	t.Helper()
	build := func(bin, source string) string {
		t.Helper()
		out := filepath.Join(dir, bin)
		cmd := exec.CommandContext(t.Context(), "go", "build", "-mod=readonly", "-buildvcs=false", "-o", out, source)
		cmd.Dir = project
		cmd.Env = append(os.Environ(), "GOWORK=off")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build previous %s: %v\n%s", bin, err, output)
		}
		return out
	}
	source, err := filepath.Abs("../testdata/upgrade/main.go")
	if err != nil {
		t.Fatal(err)
	}
	// The fixture must import the module name declared by the previous
	// checkout. This also supports projects from before the first tag.
	list := exec.CommandContext(t.Context(), "go", "list", "-mod=readonly", "-m", "-f", "{{.Path}}")
	list.Dir = project
	list.Env = append(os.Environ(), "GOWORK=off")
	previous, err := list.Output()
	if err != nil {
		t.Fatal("read previous module path", err)
	}
	producer, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	producer = bytes.ReplaceAll(producer, []byte(`"github.com/v-grabko1999/seagull_example/`), []byte(`"`+string(bytes.TrimSpace(previous))+"/"))
	source = filepath.Join(dir, "producer.go")
	if err := os.WriteFile(source, producer, 0600); err != nil {
		t.Fatal(err)
	}
	server := build("server", "./cmd/server")
	client := build("client", source)
	url, stop := previousServer(t, server, dir, path)
	defer stop()
	var request bytes.Buffer
	if err := json.NewEncoder(&request).Encode(struct{ URL, Name, Password, Body string }{url, name, password, body}); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), client)
	cmd.Dir, cmd.Stdin, cmd.Stderr = dir, &request, os.Stderr
	data, err := cmd.Output()
	if err != nil {
		t.Fatal("seed previous project", err)
	}
	var state struct {
		Ticket string
		Saved  contracts.Message
	}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal("previous fixture", err)
	}
	return state.Ticket, state.Saved
}

func previousServer(t *testing.T, bin, dir, path string) (string, func()) {
	t.Helper()
	abs, err := filepath.Abs(bin)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), abs, "-db", path, "-addr", addr)
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	stop := func() {
		_ = cmd.Process.Signal(os.Interrupt)
		select {
		case err := <-done:
			if err != nil {
				t.Error("previous server", err)
			}
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			<-done
			t.Error("previous server did not stop")
		}
	}
	timeout := time.After(15 * time.Second)
	for {
		select {
		case err := <-done:
			t.Fatalf("previous server exited: %v", err)
		case <-timeout:
			stop()
			t.Fatal("previous server did not start")
		case <-time.After(50 * time.Millisecond):
			conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
			if err == nil {
				conn.Close()
				return "http://" + addr, stop
			}
		}
	}
}
