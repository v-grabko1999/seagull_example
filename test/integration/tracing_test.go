package integration

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/v-grabko1999/seagull-rpc/cluster"
	"github.com/v-grabko1999/seagull-rpc/dev"
	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

type sendRecorder struct {
	*tracetest.SpanRecorder
	sent chan struct{}
}

func (r *sendRecorder) OnEnd(s sdktrace.ReadOnlySpan) {
	r.SpanRecorder.OnEnd(s)
	select {
	case r.sent <- struct{}{}:
	default:
	}
}

func TestPlacementTrace(t *testing.T) {
	rec := &sendRecorder{SpanRecorder: tracetest.NewSpanRecorder(), sent: make(chan struct{}, 64)}
	runtime, err := dev.Local(t.Context(), dev.Process(rec), dev.Sample(1))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := runtime.Close(); err != nil {
			t.Error(err)
		}
	})
	d := startClusterContext(t, runtime.Context(), server.Options{})
	c, err := testkit.DialTransportContext(runtime.Context(), d.url, nil, "ws")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	if err := c.Conn.Call(t.Context(), "Chat.History", struct{}{}, &contracts.History{}); err == nil {
		t.Fatal("guest admitted")
	}
	state, err := c.Enter("Tracing", "trace-private-password", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Conn.Call(t.Context(), "Chat.History", struct{}{}, &contracts.History{}); err != nil {
		t.Fatal(err)
	}
	worker, err := d.worker(runtime.Context(), "c", "chat", 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := worker.Close(); err != nil {
			t.Error(err)
		}
	})
	d.wait(t, func(nodes map[string]cluster.Status) bool { _, ok := nodes["c"]; return ok })
	q := sendDTO("private-operation")
	q.Body = "private-message"
	if err := c.Chat().SendContext(t.Context(), &q, &contracts.Message{}); err != nil {
		t.Fatal(err)
	}
	var root trace.TraceID
	var local, denied bool
	attrs := func(s sdktrace.ReadOnlySpan) map[string]string {
		m := map[string]string{}
		for _, a := range s.Attributes() {
			m[string(a.Key)] = a.Value.AsString()
		}
		return m
	}
	// Wait for the asynchronously delivered callback and its outbound span.
	deadline := time.After(5 * time.Second)
	for {
		complete := false
		for _, s := range rec.Ended() {
			if s.Name() == "Inbox.Receive" && s.SpanKind() == trace.SpanKindClient && attrs(s)["seagull.side"] == "server" {
				complete = true
			}
		}
		if complete {
			break
		}
		select {
		case <-rec.sent:
		case <-deadline:
			t.Fatal("missing reverse RPC client span")
		}
	}
	ended := rec.Ended()
	for _, s := range ended {
		if s.Name() == "Chat.Send" && s.SpanKind() == trace.SpanKindClient {
			root = s.SpanContext().TraceID()
		}
		if s.Name() == "Chat.History" && attrs(s)["seagull.local_reason"] == "no_nodes" {
			local = true
		}
		if s.Name() == "seagull.admission" && s.Status().Code == codes.Error {
			denied = true
		}
		raw := fmt.Sprint(s.Name(), s.Attributes(), s.Events(), s.Status())
		for _, secret := range []string{state.Ticket, "private-operation", "private-message", "trace-private-password", d.creds["c"].Token} {
			if secret != "" && strings.Contains(raw, secret) {
				t.Fatalf("span %s includes sensitive data", s.Name())
			}
		}
	}
	if !root.IsValid() || !local || !denied {
		t.Fatalf("root=%v local=%t denied=%t", root, local, denied)
	}
	// Verify actual parent IDs and exclude hidden callback traffic.
	child := func(parent trace.SpanID, name string, kind trace.SpanKind, node string) trace.SpanID {
		t.Helper()
		for _, s := range ended {
			if s.SpanContext().TraceID() != root || s.Parent().SpanID() != parent || s.Name() != name || s.SpanKind() != kind {
				continue
			}
			if s.EndTime().Before(s.StartTime()) || s.Status().Code == codes.Error || attrs(s)["seagull.node"] != node {
				t.Fatalf("invalid span %s %+v", name, attrs(s))
			}
			return s.SpanContext().SpanID()
		}
		for _, s := range ended {
			if s.SpanContext().TraceID() == root {
				t.Logf("span=%s kind=%s id=%s parent=%s side=%s node=%s", s.Name(), s.SpanKind(), s.SpanContext().SpanID(), s.Parent().SpanID(), attrs(s)["seagull.side"], attrs(s)["seagull.node"])
			}
		}
		t.Fatalf("missing %s (%s) parent=%s in trace %s", name, kind, parent, root)
		return trace.SpanID{}
	}
	client := child(trace.SpanID{}, "Chat.Send", trace.SpanKindClient, "")
	server := child(client, "Chat.Send", trace.SpanKindServer, "c")
	admission := child(server, "seagull.admission", trace.SpanKindInternal, "")
	forward := child(server, "Chat.Send", trace.SpanKindClient, "c")
	node := child(forward, "Chat.Send", trace.SpanKindServer, "c")
	child(node, "room.Add", trace.SpanKindInternal, "c")
	reverse := child(admission, "Inbox.Receive", trace.SpanKindClient, "")
	child(reverse, "Inbox.Receive", trace.SpanKindServer, "")
	var servers int
	for _, s := range ended {
		if s.SpanContext().TraceID() != root {
			continue
		}
		if s.SpanKind() == trace.SpanKindServer {
			servers++
		}
		if strings.HasPrefix(s.Name(), "Dependency.") || strings.HasPrefix(s.Name(), "Node.") || s.Name() == "Auth.Check" && s.SpanKind() != trace.SpanKindInternal {
			t.Fatalf("unexpected network operation %s", s.Name())
		}
	}
	if servers != 3 {
		t.Fatalf("network request count=%d, want two sends and one delivery", servers)
	}
}
