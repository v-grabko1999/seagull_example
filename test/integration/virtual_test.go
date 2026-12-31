package integration

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

// The PWA uses only the transport. No Go client wrapper should
// prepare the request on behalf of the virtual client.
func TestNativeAndVirtualChat(t *testing.T) {
	h, stop, err := server.New(context.Background(), http.NotFoundHandler(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop() })
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	dial := func() *testkit.Client {
		c, err := testkit.Dial(srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		return c
	}
	web, guest, native := dial(), dial(), dial()
	credentials := contracts.Credentials{Login: "Ruta", Password: "test-password"}
	var p contracts.Profile
	if err := web.Conn.Call(t.Context(), "VirtualAccounts.Register", &contracts.RegisterRequest{Credentials: credentials}, &p); err != nil {
		t.Fatal(err)
	}
	if err := web.Conn.Call(t.Context(), "VirtualAccounts.Login", &contracts.LoginRequest{Credentials: credentials}, &p); err != nil {
		t.Fatal(err)
	}
	body := func(text string) *contracts.SendRequest {
		return &contracts.SendRequest{
			Text: contracts.Text{Body: text}, Operation: contracts.Operation{OperationID: "same-operation"},
		}
	}
	send := func(c *testkit.Client, text string) (contracts.Message, error) {
		var m contracts.Message
		err := c.Conn.Call(t.Context(), "VirtualChat.Send", body(text), &m)
		return m, err
	}
	if _, err := send(guest, "  "); err == nil || !strings.Contains(err.Error(), "Message") {
		t.Fatalf("validation order: %v", err)
	}
	if _, err := send(guest, "text"); err == nil || !strings.Contains(err.Error(), "Sign in") {
		t.Fatalf("session leak: %v", err)
	}
	for _, method := range []string{"Chat.Send", "VirtualChat.Send"} {
		var invalid *rpc.Error
		err := guest.Conn.Call(t.Context(), method, body(" "), &contracts.Message{})
		if !errors.As(err, &invalid) || invalid.Code != rpc.InvalidArgument || invalid.Field != "Body" {
			t.Fatalf("%s missing field: %#v", method, err)
		}
	}
	raw := body("  " + strings.Repeat("ї", 1000) + "  ")
	raw.OperationID = "normalize"
	var normalized contracts.Message
	if err := web.Conn.Call(t.Context(), "Chat.Send", raw, &normalized); err != nil || normalized.Body != strings.Repeat("ї", 1000) {
		t.Fatalf("server Prepare: %v", err)
	}
	m, err := send(web, "  From the shore  ")
	if err != nil || m.Author != credentials.Login || m.Body != "From the shore" {
		t.Fatalf("virtual %v: %v", m, err)
	}
	if same, err := send(web, "  From the shore  "); err != nil || same != m {
		t.Fatalf("retry: %v, %v", same, err)
	}
	if _, err := send(web, "different text"); err == nil {
		t.Fatal("one ID accepted two different messages")
	}
	credentials.Login = "Taras"
	if err := native.Accounts().Register(&contracts.RegisterRequest{Credentials: credentials}, &p); err != nil {
		t.Fatal(err)
	}
	if err := native.Accounts().Login(&contracts.LoginRequest{Credentials: credentials}, &p); err != nil {
		t.Fatal(err)
	}
	q := body("  From the sea  ")
	var second contracts.Message
	if err := native.Chat().Send(q, &second); err != nil {
		t.Fatal(err)
	}
	if q.User() != "Taras" || q.Body != "From the sea" || second.Body != q.Body || second.ID == m.ID {
		t.Fatalf("local preparation or ID scope: %v, %v", q, second)
	}
	var history contracts.History
	if err := web.Conn.Call(t.Context(), "VirtualChat.History", &contracts.HistoryRequest{}, &history); err != nil || len(history.Messages) != 3 {
		t.Fatalf("history: %v %v", history, err)
	}
	if err := guest.Conn.Call(t.Context(), "Chat.History", &contracts.HistoryRequest{}, &history); err == nil {
		t.Fatal("the direct call bypassed server authorization")
	}
	// Client-side validation can be tested without a running server.
	native.Close()
	if err := native.Chat().Send(body("  "), &second); err == nil || !strings.Contains(err.Error(), "Message") {
		t.Fatalf("client skipped Validate: %v", err)
	}
}
