package integration

import (
	"context"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull-rpc/telemetry"
	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

type channelTelemetryKey struct{}
type channelObservation struct{ method, stage, transport string }
type channelTelemetryProvider struct {
	mu           sync.Mutex
	starts, ends map[string]int
	measurements []channelObservation
	fields       []string
}
type channelInstruments struct {
	provider *channelTelemetryProvider
	service  string
}
type channelSpan struct {
	provider *channelTelemetryProvider
	method   string
}
type channelCounter struct{}
type channelLogHandler struct{ provider *channelTelemetryProvider }

func (p *channelTelemetryProvider) Telemetry(service string) telemetry.Telemetry {
	return channelInstruments{p, service}
}
func (p *channelTelemetryProvider) Logger(string) telemetry.Logger {
	return slog.New(channelLogHandler{p})
}
func (i channelInstruments) Start(ctx context.Context, method string, attrs ...slog.Attr) (context.Context, telemetry.Span) {
	i.provider.mu.Lock()
	for _, a := range attrs {
		i.provider.fields = append(i.provider.fields, a.String())
	}
	if i.service == "rpc" {
		i.provider.starts[method]++
	}
	i.provider.mu.Unlock()
	if i.service == "rpc" {
		ctx = context.WithValue(ctx, channelTelemetryKey{}, method)
	}
	return ctx, channelSpan{i.provider, i.service + "/" + method}
}
func (i channelInstruments) Record(ctx context.Context, m telemetry.Measurement) {
	method, _ := ctx.Value(channelTelemetryKey{}).(string)
	i.provider.mu.Lock()
	defer i.provider.mu.Unlock()
	i.provider.fields = append(i.provider.fields, fmt.Sprint(m))
	if i.service == "channel" {
		i.provider.measurements = append(i.provider.measurements, channelObservation{method, m.Name, m.Transport})
	}
}
func (channelInstruments) Counter(string) telemetry.Counter         { return channelCounter{} }
func (channelInstruments) Capture(context.Context) telemetry.Origin { return nil }
func (channelCounter) Add(context.Context, int64)                   {}
func (s channelSpan) Error(error)                                   {}
func (s channelSpan) End() {
	if !strings.HasPrefix(s.method, "rpc/") {
		return
	}
	s.provider.mu.Lock()
	s.provider.ends[strings.TrimPrefix(s.method, "rpc/")]++
	s.provider.mu.Unlock()
}
func (channelLogHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h channelLogHandler) Handle(_ context.Context, r slog.Record) error {
	h.provider.mu.Lock()
	defer h.provider.mu.Unlock()
	h.provider.fields = append(h.provider.fields, r.Message)
	r.Attrs(func(a slog.Attr) bool { h.provider.fields = append(h.provider.fields, a.String()); return true })
	return nil
}
func (h channelLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h.provider.mu.Lock()
	for _, a := range attrs {
		h.provider.fields = append(h.provider.fields, a.String())
	}
	h.provider.mu.Unlock()
	return h
}
func (h channelLogHandler) WithGroup(string) slog.Handler { return h }

func TestCustomProviderObservesRPCAndChannel(t *testing.T) {
	p := &channelTelemetryProvider{starts: make(map[string]int), ends: make(map[string]int)}
	ctx := telemetry.WithProvider(t.Context(), p)
	handler, _, stop, err := server.Start(ctx, nil, filepath.Join(t.TempDir(), "chat.db"), server.Options{Local: true, Dir: filepath.Join(t.TempDir(), "nodes")})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	host := httptest.NewServer(handler)
	defer host.Close()
	events := make(chan testkit.Event, 1)
	c, err := testkit.DialTransportContext(ctx, host.URL, func(e testkit.Event) { events <- e }, "ws")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if got := c.Conn.Session().Stats().Transport; got != "ws" {
		t.Fatalf("transport = %s, want ws", got)
	}
	const user, password, body, operation = "ProviderPrivateUser", "provider-private-password", "provider-private-body", "provider-private-operation"
	if _, err := c.Enter(user, password, true); err != nil {
		t.Fatal(err)
	}
	post, err := c.PostWithID(body, operation)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-events:
		if event.Message.ID != post.Message.ID {
			t.Fatal("unexpected callback")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing callback")
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		p.mu.Lock()
		ready := true
		missing := []string{}
		for _, method := range []string{"Chat.Send", "Inbox.Receive"} {
			if p.starts[method] == 0 || p.ends[method] == 0 {
				ready = false
				missing = append(missing, method+" span")
			}
			for _, stage := range []string{"encode", "seal", "frame.write", "open", "decode"} {
				found := false
				for _, m := range p.measurements {
					if m.method == method && m.stage == stage && m.transport == "ws" {
						found = true
						break
					}
				}
				if !found {
					ready = false
					missing = append(missing, method+"/"+stage)
				}
			}
		}
		for _, field := range p.fields {
			for _, secret := range []string{user, password, body, operation} {
				if strings.Contains(field, secret) {
					p.mu.Unlock()
					t.Fatal("RPC argument appeared in telemetry or logs")
				}
			}
		}
		p.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing RPC-associated telemetry: %v", missing)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
