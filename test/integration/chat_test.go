package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

func TestChat(t *testing.T) {
	h, stop, err := server.New(context.Background(), http.NotFoundHandler(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	srv := httptest.NewServer(h)
	defer srv.Close()
	dial := func(receive func(testkit.Event)) *testkit.Client {
		c, err := testkit.Dial(srv.URL, receive)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		return c
	}
	updates := make(chan testkit.Event, 2)
	a := dial(nil)
	b := dial(func(m testkit.Event) { updates <- m })
	guest := dial(nil)
	send := func(c *testkit.Client, body string) error {
		return c.Conn.Call(t.Context(), "Chat.Send", &contracts.SendRequest{Operation: contracts.Operation{OperationID: "test-op"}, Text: contracts.Text{Body: body}}, &contracts.Message{})
	}
	if err := send(guest, "  "); err == nil || !strings.Contains(err.Error(), "Message") {
		t.Fatalf("Validate before Auth: %v", err)
	}
	if err := send(guest, "hello"); err == nil || !strings.Contains(err.Error(), "Sign in") {
		t.Fatalf("Auth: %v", err)
	}
	cred := contracts.Credentials{Login: "Marta", Password: "test-only-password"}
	var p contracts.Profile
	for i, c := range []*testkit.Client{a, b} {
		if i > 0 {
			cred.Login = "Oleg"
		}
		if err := c.Accounts().Register(&contracts.RegisterRequest{Credentials: cred}, &p); err != nil {
			t.Fatal(err)
		}
		if err := c.Accounts().Register(&contracts.RegisterRequest{Credentials: cred}, &p); err == nil {
			t.Fatal("duplicate registration")
		}
		if err := c.Accounts().Login(&contracts.LoginRequest{Credentials: cred}, &p); err != nil {
			t.Fatal(err)
		}
		if c.Conn.Session().Endpoint().State().Get("user") != cred.Login || p.Name != cred.Login {
			t.Fatal("session mismatch")
		}
	}
	cred.Password = "incorrect"
	if err := guest.Accounts().Login(&contracts.LoginRequest{Credentials: cred}, &p); err == nil || guest.Conn.Session().Endpoint().State().Get("user") != "" {
		t.Fatal("unexpected authorization")
	}
	var out contracts.Message
	if err := a.Chat().Send(&contracts.SendRequest{Operation: contracts.Operation{OperationID: "test-op"}, Text: contracts.Text{Body: "  Hello!  "}}, &out); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-updates:
		if m.Message != out || m.Author != "Marta" || m.Body != "Hello!" {
			t.Fatalf("%+v", m)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("message did not arrive")
	}
	var history contracts.History
	if err := b.Chat().History(&contracts.HistoryRequest{}, &history); err != nil || len(history.Messages) != 1 || history.Messages[0] != out {
		t.Fatalf("history %v %v", history, err)
	}
	if err := guest.Chat().History(&contracts.HistoryRequest{}, &history); err == nil {
		t.Fatal("guest obtained access")
	}
}
