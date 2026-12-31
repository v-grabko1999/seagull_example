package desktop

import (
	"net/http/httptest"
	"testing"

	"github.com/v-grabko1999/seagull_example/clients/apps/wails/internal/client"
	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/internal/server"
)

func TestRetryAfterReconnect(t *testing.T) {
	h, stop, err := server.New(t.Context(), nil, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	srv := httptest.NewServer(h)
	defer srv.Close()
	b := &Bridge{server: testServer(t, srv.URL), emit: func(string, any) {}}
	defer b.Close()
	if err := b.Enter("retry-user", "example-123", true); err != nil {
		t.Fatal(err)
	}
	c, err := b.link.Current()
	if err != nil {
		t.Fatal(err)
	}
	// The server committed this operation; simulate losing its reply.
	m, err := c.Post("", "draft")
	if err != nil {
		t.Fatal(err)
	}
	b.pending = client.Pending{Body: "draft", Operation: contracts.Operation{OperationID: m.OperationID}}
	b.pendingUser = b.View().Name
	b.actions.Lock()
	b.link.Close()
	b.state.end(0, "")
	b.actions.Unlock()
	if err := b.Enter("retry-user", "example-123", false); err != nil {
		t.Fatal(err)
	}
	peer, err := testServer(t, srv.URL).Dial(func(client.Message) {})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if _, err := peer.Enter("direct-user", "example-123", true); err != nil {
		t.Fatal(err)
	}
	current, err := b.link.Current()
	if err != nil {
		t.Fatal(err)
	}
	recipients, err := current.Recipients()
	if err != nil || len(recipients) != 1 {
		t.Fatal(err, recipients)
	}
	if err := b.Send(recipients[0].ID, "private draft"); err != nil {
		t.Fatal(err)
	}
	if b.pending.Body != "draft" || b.pending.Operation.OperationID != m.OperationID {
		t.Fatal("direct message replaced the pending room publication")
	}
	if err := b.Send("", "draft"); err != nil {
		t.Fatal(err)
	}
	if got := len(b.View().Messages); got != 2 {
		t.Fatalf("retry created %d messages", got)
	}
	if b.pending.Operation.OperationID != "" {
		t.Fatal("acknowledged operation retained")
	}
	if err := b.Send("", "draft"); err != nil {
		t.Fatal(err)
	}
	if got := len(b.View().Messages); got != 3 {
		t.Fatalf("new send produced %d messages", got)
	}

	b.pending = client.Pending{Body: "old", Operation: contracts.Operation{OperationID: "old-operation"}}
	b.pendingUser = b.View().Name
	if err := b.Send("", "new"); err != nil {
		t.Fatal(err)
	}
	if b.pending.Operation.OperationID != "" {
		t.Fatal("old draft retained")
	}
	b.pending = client.Pending{Body: "old", Operation: contracts.Operation{OperationID: "old-operation"}}
	b.pendingUser = b.View().Name
	if err := b.Logout(false); err != nil {
		t.Fatal(err)
	}
	if b.pending.Operation.OperationID != "" {
		t.Fatal("logout retained operation")
	}
	b.pending = client.Pending{Body: "old", Operation: contracts.Operation{OperationID: "old-operation"}}
	b.pendingUser = "retry-user"
	if err := b.Enter("other-user", "example-123", true); err != nil {
		t.Fatal(err)
	}
	if b.pending.Operation.OperationID != "" {
		t.Fatal("operation transferred to another user")
	}
	if err := b.Send("", "old"); err != nil {
		t.Fatal(err)
	}
	if b.pending.Operation.OperationID != "" {
		t.Fatal("new user's operation retained")
	}
}
