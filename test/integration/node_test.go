package integration

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

func TestChatServicePlacement(t *testing.T) {
	d := newDemoCluster(t, false)
	conf := d.cfg
	c, err := testkit.Dial(d.url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Enter("Marta", "test-only-123", true); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.Chat().HistoryContext(cancelled, &contracts.HistoryRequest{}, &contracts.History{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("HistoryContext: %v", err)
	}
	send := func(body string) {
		t.Helper()
		m, err := c.Post(body)
		if err != nil || m.Author != "Marta" || m.Body != strings.TrimSpace(body) {
			t.Fatal(m, err)
		}
	}
	send("locally")
	join := func(id string) func() {
		t.Helper()
		w := d.join(t, id, 2, "chat")
		return func() { w.Close() }
	}
	off := join("chat-1")
	send("  node  ")
	if n := conf.Gateway.Nodes()["chat-1"].Calls; n != 1 {
		t.Fatalf("want 1 remote call, got %d", n)
	}
	guest, err := testkit.Dial(d.url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer guest.Close()
	var history contracts.History
	if err := guest.Conn.Call(t.Context(), "Chat.History", struct{}{}, &history); err == nil {
		t.Fatal("guest")
	}
	if err := c.Conn.Call(t.Context(), "Node.Join", struct{}{}, &struct{}{}); err == nil {
		t.Fatal("public node control")
	}
	if err := c.Conn.Call(t.Context(), "VirtualChat.History", struct{}{}, &history); err != nil || len(history.Messages) != 2 {
		t.Fatal(err, history)
	}
	off2 := join("chat-2")
	before := conf.Gateway.Nodes()
	send("second")
	after := conf.Gateway.Nodes()
	preferred := "chat-1"
	if after["chat-2"].Calls > before["chat-2"].Calls {
		preferred = "chat-2"
	}
	if err := c.Chat().Peers(&contracts.HistoryRequest{}, &contracts.OnlinePeers{}); err != nil {
		t.Fatal(err)
	}
	if conf.Gateway.Nodes()[preferred].Calls != after[preferred].Calls+1 {
		t.Fatal("room did not stay on the same node")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	s, err := c.Conn.OpenStream(ctx, "VirtualChat.Export", struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(s)
	if err != nil {
		t.Fatal(err)
	}
	var count contracts.ChatExportResponse
	if err := s.Result(&count); err != nil || count.Count != 3 || !bytes.Contains(data, []byte("second")) {
		t.Fatal(err, string(data), count)
	}
	if preferred == "chat-1" {
		off()
	} else {
		off2()
	}
	for len(conf.Gateway.Nodes()) != 1 {
		select {
		case <-ctx.Done():
			t.Fatal("preferred worker not released")
		case <-time.After(5 * time.Millisecond):
		}
	}
	send("fallback node")
	for id, status := range conf.Gateway.Nodes() {
		if status.Calls <= after[id].Calls {
			t.Fatal("remaining worker unused")
		}
	}
	off()
	off2()
	for len(conf.Gateway.Nodes()) != 0 {
		select {
		case <-ctx.Done():
			t.Fatal("workers not released")
		case <-time.After(time.Millisecond * 5):
		}
	}
	send("local again")
	if err := c.Chat().History(&contracts.HistoryRequest{}, &history); err != nil || len(history.Messages) != 5 {
		t.Fatal(err, history)
	}
}
