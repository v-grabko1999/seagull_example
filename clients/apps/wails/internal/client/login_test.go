package client

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

func TestPersistentLogin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.db")
	start := func() (*httptest.Server, func()) {
		h, stop, err := server.New(t.Context(), http.NotFoundHandler(), path)
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(h)
		return srv, func() {
			srv.Close()
			if err := stop(); err != nil {
				t.Fatal(err)
			}
		}
	}
	srv, stop := start()
	dial := func() *Client {
		c, err := testServer(t, srv.URL).Dial(nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		return c
	}
	enter := func(register bool) string {
		c := dial()
		defer c.Close()
		state, err := c.Enter("Marta", "example-123", register)
		if err != nil || state.Ticket == "" {
			t.Fatal("no ticket", err)
		}
		return state.Ticket
	}
	a, b := enter(true), enter(false)
	if a == b {
		t.Fatal("same ticket")
	}
	stop()
	srv, stop = start()
	resume := func(ticket string) *Client {
		c := dial()
		state, err := c.Resume(ticket)
		if err != nil || state.Name != "Marta" {
			t.Fatal("resume", err)
		}
		return c
	}
	denied := func(ticket string) {
		c := dial()
		defer c.Close()
		_, err := c.Resume(ticket)
		var remote *rpc.Error
		if !errors.As(err, &remote) || remote.Code != 401 {
			t.Fatalf("expected 401, got %v", err)
		}
	}
	disconnected := func(c *Client) {
		select {
		case <-c.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("still connected")
		}
	}
	first, tab, second := resume(a), resume(a), resume(b)
	if err := first.Logout(false); err != nil {
		t.Fatal(err)
	}
	disconnected(tab)
	denied(a)
	if _, err := first.Post("", "no"); err == nil {
		t.Fatal("logout still authorized")
	}
	if _, err := second.Post("", "yes"); err != nil {
		t.Fatal(err)
	}
	third := enter(false)
	live := resume(third)
	if err := second.Logout(true); err != nil {
		t.Fatal(err)
	}
	disconnected(live)
	stop()
	srv, stop = start()
	defer stop()
	denied(a)
	denied(b)
	denied(third)
	resume(enter(false)).Close()
}

func TestRetryRetainsUnacknowledgedOperation(t *testing.T) {
	h, stop, err := server.New(t.Context(), nil, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	srv := httptest.NewServer(h)
	defer srv.Close()
	c, err := testServer(t, srv.URL).Dial(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	const body = "Retry after signing in"
	if _, err := c.Post("", body); err == nil {
		t.Fatal("guest posted a message")
	}
	op := c.pending.operation.OperationID
	if op == "" || c.pending.body != body {
		t.Fatal("missing pending operation")
	}
	if _, err := c.Enter("Oleg", "example-123", true); err != nil {
		t.Fatal(err)
	}
	msg, err := c.Post("", body)
	if err != nil || msg.OperationID != op || c.pending.operation.OperationID != "" || c.pending.body != "" {
		t.Fatal("retry must settle the original operation", err)
	}
	next, err := c.Post("", body)
	if err != nil || next.OperationID == op || next.OperationID == "" || next.ID == msg.ID {
		t.Fatal("acknowledged operation reused", err)
	}
}

func TestLogoutCreatesFreshSession(t *testing.T) {
	h, stop, err := server.New(t.Context(), nil, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	srv := httptest.NewServer(h)
	defer srv.Close()
	c, err := testServer(t, srv.URL).Dial(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Enter("first", "example-123", true); err != nil {
		t.Fatal(err)
	}
	old := c.conn.Session()
	failures, err := c.conn.CallBatch(t.Context(), []rpc.BatchCall{{
		Method: "Accounts.Logout", Args: &contracts.LogoutRequest{All: true}, Reply: new(contracts.Empty),
	}})
	if err != nil || len(failures) != 1 || failures[0] == nil {
		t.Fatalf("batch logout should be rejected: %v, %v", failures, err)
	}
	if _, err := c.Post("", "after rejected logout"); err != nil {
		t.Fatal("rejected batch logout revoked an active grant:", err)
	}
	if err := c.Logout(false); err != nil {
		t.Fatal(err)
	}
	if next := c.conn.Session(); next == nil || next.ID() == old.ID() {
		t.Fatalf("logout did not establish a fresh session (old session context: %v)", old.Context().Err())
	}
	select {
	case <-old.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("old session did not close")
	}
	if _, err := c.Enter("second", "example-123", true); err != nil {
		t.Fatal("login in fresh session:", err)
	}
	if _, err := c.Post("", "new identity"); err != nil {
		t.Fatal(err)
	}
}

func testServer(t *testing.T, base string) Server {
	t.Helper()
	key, err := testkit.Identity(base)
	if err != nil {
		t.Fatal(err)
	}
	return Server{URL: base, Key: key}
}
