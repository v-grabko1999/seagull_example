package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/internal/server"
)

func TestDirectChat(t *testing.T) {
	for _, profile := range []string{"quic", "webrtc"} {
		t.Run(profile, func(t *testing.T) { testDirectChat(t, profile) })
	}
}

func testDirectChat(t *testing.T, transport string) {
	h, stop, err := server.New(t.Context(), http.NotFoundHandler(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	host := httptest.NewServer(h)
	defer host.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	received := make(chan Message, 8)
	login := func(name string, receive func(Message)) *Client {
		var c *Client
		var err error
		if transport == "quic" {
			c, err = testServer(t, host.URL).Dial(receive)
		} else {
			c, err = testServer(t, host.URL).dialTransport(receive, transport)
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		if name == "" {
			return c
		}
		credentials := contracts.Credentials{Login: name, Password: "test-peer-password"}
		var profile contracts.Profile
		if err = c.Accounts().Register(&contracts.RegisterRequest{Credentials: credentials}, &profile); err != nil {
			t.Fatal(err)
		}
		if err = c.Accounts().Login(&contracts.LoginRequest{Credentials: credentials}, &profile); err != nil {
			t.Fatal(err)
		}
		return c
	}
	a := login("Nina", nil)
	b := login("Andriy", func(m Message) { received <- m })
	guest := login("", nil)
	var online contracts.OnlinePeers
	if err = a.Chat().Peers(&contracts.HistoryRequest{}, &online); err != nil || len(online.Peers) != 1 || online.Peers[0].Name != "Andriy" {
		t.Fatal(err, online)
	}
	target := online.Peers[0].ID
	if st, err := guest.conn.OpenPeerStream(ctx, target, "Direct.Message", contracts.Operation{OperationID: "test"}); err == nil {
		st.Close()
		t.Fatal("guest admitted")
	}
	for _, c := range []*Client{a, b} {
		for c.conn.Session().Stats().Transport != transport {
			select {
			case <-ctx.Done():
				t.Fatal("no upgrade to", transport)
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	const body = "Direct message"
	d, err := a.directFor(a.conn.Session())
	if err != nil {
		t.Fatal(err)
	}
	draft := directDraft{peer: target, body: body}
	var firstID string
	_, err = d.send(draft, func(ctx context.Context, operation string) (Message, error) {
		firstID = operation
		if _, err := a.sendDirect(ctx, target, "Andriy", body, operation); err != nil {
			return Message{}, err
		}
		// The recipient applied the operation, but the sender lost its ACK.
		return Message{}, errDirectUncertain
	})
	if !errors.Is(err, errDirectUncertain) {
		t.Fatalf("lost confirmation: %v", err)
	}
	sent, err := a.Post(target, body)
	if err != nil || sent.Recipient != "Andriy" || sent.Body != body || sent.OperationID != firstID {
		t.Fatal(err, sent)
	}
	select {
	case got := <-received:
		if got.Author != "Nina" || got.Recipient != "Andriy" || got.Body != sent.Body || got.OperationID != sent.OperationID {
			t.Fatal(got)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := a.sendDirect(ctx, target, "Andriy", "Different text", firstID); err == nil {
		t.Fatal("conflicting operation accepted")
	} else {
		var remote *rpc.Error
		if !errors.As(err, &remote) || remote.Code != 409 {
			t.Fatalf("conflicting operation: %v", err)
		}
	}
	select {
	case got := <-received:
		t.Fatalf("retry or conflicting operation was displayed: %+v", got)
	default:
	}
	c := login("Olena", nil)
	if _, err := c.sendDirect(ctx, target, "Andriy", "From someone else", firstID); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-received:
		if got.Author != "Olena" || got.OperationID != firstID {
			t.Fatal(got)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := d.send(draft, func(_ context.Context, operation string) (Message, error) {
		if operation == firstID {
			t.Fatal("acknowledged operation reused")
		}
		firstID = operation
		return Message{}, errDirectUncertain
	}); !errors.Is(err, errDirectUncertain) {
		t.Fatal(err)
	}
	if err := a.Logout(false); err != nil {
		t.Fatal(err)
	}
	if _, err := d.send(draft, func(context.Context, string) (Message, error) {
		t.Fatal("request attempted from a retired session")
		return Message{}, nil
	}); !errors.Is(err, errDirectSession) {
		t.Fatal(err)
	}
	if _, err := a.Enter("Nina", "test-peer-password", false); err != nil {
		t.Fatal(err)
	}
	again, err := a.Post(target, body)
	if err != nil || again.OperationID == firstID {
		t.Fatalf("operation carried to next session: %+v, %v", again, err)
	}
	select {
	case <-received:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := b.Logout(false); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Enter("Andriy", "test-peer-password", false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.sendDirect(ctx, b.conn.Session().ID(), "Andriy", body, again.OperationID); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-received:
		if got.OperationID != again.OperationID {
			t.Fatal(got)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var history contracts.History
	if err = b.Chat().History(&contracts.HistoryRequest{}, &history); err != nil || len(history.Messages) != 0 {
		t.Fatal(err, history)
	}
}

func TestDirectReceiptLimit(t *testing.T) {
	d := &directSession{receipts: make(map[directReceipt]string)}
	for i := range maxDirectReceipts {
		d.receipts[directReceipt{sender: "alice", operation: strconv.Itoa(i)}] = "text"
	}
	if known, err := d.checkReceipt(directReceipt{sender: "alice", operation: "0"}, "text"); err != nil || !known {
		t.Fatalf("existing receipt at capacity: known=%t, err=%v", known, err)
	}
	known, err := d.checkReceipt(directReceipt{sender: "bob", operation: "0"}, "other text")
	var remote *rpc.Error
	if known || !errors.As(err, &remote) || remote.Code != 429 {
		t.Fatalf("new receipt at capacity: known=%t, err=%v", known, err)
	}
}
