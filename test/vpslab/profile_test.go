package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull-rpc/channel"
	"github.com/v-grabko1999/seagull-rpc/channel/seagull"
	"github.com/v-grabko1999/seagull-rpc/client"
	"github.com/v-grabko1999/seagull-rpc/cluster"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull-rpc/server"
	"github.com/v-grabko1999/seagull-rpc/telemetry"
)

type labProvider struct {
	telemetry.Provider
	mu     sync.Mutex
	starts map[string]int
}
type labInstrument struct {
	telemetry.Telemetry
	owner   *labProvider
	service string
}

func (p *labProvider) Telemetry(name string) telemetry.Telemetry {
	return labInstrument{Telemetry: p.Provider.Telemetry(name), owner: p, service: name}
}
func (i labInstrument) Start(ctx context.Context, name string, attrs ...slog.Attr) (context.Context, telemetry.Span) {
	i.owner.mu.Lock()
	i.owner.starts[i.service]++
	i.owner.mu.Unlock()
	return i.Telemetry.Start(ctx, name, attrs...)
}

func TestProfileMeterTelemetry(t *testing.T) {
	m := &meter{}
	base := &labProvider{Provider: telemetry.FromContext(context.Background()), starts: make(map[string]int)}
	provider := meterProvider{base: base, meter: m}
	ctx := context.Background()
	rpc := provider.Telemetry("rpc")
	call := func(side, kind, name string, failure bool) {
		_, span := rpc.Start(ctx, name, slog.String("seagull.side", side), slog.String("span.kind", kind))
		if failure {
			span.Error(errors.New("private details"))
		}
		span.End()
		span.End() // Each observed operation is counted at most once.
	}
	// Before the measurement window nothing is retained.
	call("server", "server", "Chat.Send", false)
	m.reset()
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { call("server", "server", "Chat.Send", false) })
		wg.Go(func() { call("node", "server", "Chat.History", true) })
		wg.Go(func() { call("gateway.node", "client", "Chat.Send", false) })
		wg.Go(func() { call("client", "client", "Chat.Send", false) })
	}
	wg.Wait()
	m.mu.Lock()
	send, history, count := m.methods["Chat.Send"], m.methods["Chat.History"], len(m.methods)
	m.mu.Unlock()
	if count != 2 || send.Calls != 20 || send.Errors != 0 || history.Calls != 20 || history.Errors != 20 {
		t.Fatalf("unexpected profile: send=%+v history=%+v methods=%d", send, history, count)
	}
	if send.MinNS < 0 || send.MaxNS < send.MinNS || send.TotalNS < send.MinNS || history.MaxNS < history.MinNS {
		t.Fatal("invalid duration totals")
	}
	// The separately configured inspector retains its channel/application
	// telemetry, without receiving duplicate RPC spans through this wrapper.
	_, other := provider.Telemetry("channel").Start(ctx, "handshake")
	other.End()
	base.mu.Lock()
	channelStarts, rpcStarts := base.starts["channel"], base.starts["rpc"]
	base.mu.Unlock()
	if channelStarts != 1 || rpcStarts != 0 {
		t.Fatalf("base provider channel=%d rpc=%d", channelStarts, rpcStarts)
	}
	m.mu.Lock()
	m.methods = nil
	m.mu.Unlock()
	call("server", "server", "Chat.Send", true)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.methods != nil {
		t.Fatal("closed measurement window retained a span")
	}
}

func TestProfileMeterRealRPC(t *testing.T) {
	m := &meter{}
	m.reset()
	ctx := telemetry.WithProvider(t.Context(), meterProvider{base: telemetry.FromContext(context.Background()), meter: m})
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	link := seagull.NewServer(seagull.ServerConfig{SignPriv: key, KeyID: "test"})
	host := httptest.NewServer(link.Handle())
	defer host.Close()
	bus, err := server.New(nil, link)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	registry := rpc.NewRegistry()
	rpc.Bind(registry, "Example.Echo", func(_ rpc.Request, in *string, out *string) error { *out = *in; return nil })
	rpc.Bind(registry, "Example.Fail", func(_ rpc.Request, _ *string, _ *string) error { return errors.New("private failure") })
	ready := make(chan *server.Session, 1)
	if err := bus.Start(ctx, server.Config{Registry: registry, Authorize: func(context.Context, []byte) (server.Authorization, error) { return server.Authorization{}, nil }, OnSession: func(s *server.Session) { ready <- s }}); err != nil {
		t.Fatal(err)
	}
	conn, err := client.New(seagull.NewClient(seagull.ClientConfig{URL: "ws" + strings.TrimPrefix(host.URL, "http"), Upgrade: seagull.WS, SignPub: pub, KeyID: "test"}))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	callbacks := rpc.NewRegistry()
	rpc.Bind(callbacks, "Client.Echo", func(_ rpc.Request, in *string, out *string) error { *out = *in; return nil })
	if err := conn.Start(ctx, client.Config{Registry: callbacks}); err != nil {
		t.Fatal(err)
	}
	var session *server.Session
	select {
	case session = <-ready:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var reply string
	if err := conn.Call(ctx, "Example.Echo", "hello", &reply); err != nil || reply != "hello" {
		t.Fatalf("echo %q: %v", reply, err)
	}
	if err := conn.Call(ctx, "Example.Fail", "private", &reply); err == nil {
		t.Fatal("missing application error")
	}
	if err := session.Call(ctx, "Client.Echo", "reverse", &reply); err != nil || reply != "reverse" {
		t.Fatalf("callback %q: %v", reply, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		m.mu.Lock()
		echo, failed, reverse := m.methods["Example.Echo"], m.methods["Example.Fail"], m.methods["Client.Echo"]
		m.mu.Unlock()
		if echo.Calls == 1 && failed.Calls == 1 && failed.Errors == 1 && reverse.Calls == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server spans echo=%+v fail=%+v callback=%+v", echo, failed, reverse)
		}
		time.Sleep(10 * time.Millisecond)
	}
	m.mu.Lock()
	raw, err := json.Marshal(profileResult{Methods: m.methods})
	m.mu.Unlock()
	if err != nil || !bytes.Contains(raw, []byte(`"Example.Echo":{"Calls":1,"Errors":0,"TotalNS":`)) {
		t.Fatalf("profile JSON format: %s %v", raw, err)
	}
}

func TestProfileMeterGatewayAndWorker(t *testing.T) {
	gatewayMeter, workerMeter := &meter{}, &meter{}
	gatewayMeter.reset()
	workerMeter.reset()
	gatewayCtx := telemetry.WithProvider(t.Context(), meterProvider{base: telemetry.FromContext(context.Background()), meter: gatewayMeter})
	workerCtx := telemetry.WithProvider(t.Context(), meterProvider{base: telemetry.FromContext(context.Background()), meter: workerMeter})
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	reg := rpc.NewRegistry()
	gateway := cluster.New("1", reg)
	service := func(worker bool) rpc.ServiceFunc {
		return func(r *rpc.Registry) {
			rpc.Bind(r, "Example.Node", func(_ rpc.Request, in *string, out *string) error {
				if !worker {
					return errors.New("unexpected local execution")
				}
				*out = *in
				return nil
			})
		}
	}
	gateway.RegisterRouted(service(false), cluster.Access{}, nil)
	start := func(registry func(*server.Server) *rpc.Registry) string {
		t.Helper()
		link := seagull.NewServer(seagull.ServerConfig{SignPriv: key, KeyID: "test"})
		bus, err := server.New(nil, link)
		if err != nil {
			t.Fatal(err)
		}
		host := httptest.NewServer(link.Handle())
		t.Cleanup(host.Close)
		t.Cleanup(func() { _ = bus.Close() })
		if err := bus.Start(gatewayCtx, server.Config{Registry: registry(bus), Authorize: func(_ context.Context, credential []byte) (server.Authorization, error) {
			return server.Authorization{Principal: channel.Principal{ID: string(credential)}}, nil
		}}); err != nil {
			t.Fatal(err)
		}
		return "ws" + strings.TrimPrefix(host.URL, "http")
	}
	nodeURL := start(func(bus *server.Server) *rpc.Registry {
		return gateway.Control(bus, func(principal, service string) bool { return principal == "node" && service == "Example" })
	})
	publicURL := start(func(*server.Server) *rpc.Registry { return reg })
	dial := func(url string) channel.Dialer {
		return seagull.NewClient(seagull.ClientConfig{URL: url, Upgrade: seagull.WS, SignPub: pub, KeyID: "test"})
	}
	worker, err := cluster.NewWorker("1", 1, service(true)).Connect(workerCtx, client.Config{Credentials: []byte("node")}, dial(nodeURL))
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	c, err := client.New(dial(publicURL))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Start(t.Context(), client.Config{Credentials: []byte("user")}); err != nil {
		t.Fatal(err)
	}
	var reply string
	if err := c.Call(t.Context(), "Example.Node", "ok", &reply); err != nil || reply != "ok" {
		t.Fatalf("node result %q: %v", reply, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		gatewayMeter.mu.Lock()
		g := gatewayMeter.methods["Example.Node"]
		gatewayMeter.mu.Unlock()
		workerMeter.mu.Lock()
		w := workerMeter.methods["Example.Node"]
		workerMeter.mu.Unlock()
		if g.Calls == 1 && w.Calls == 1 && g.Errors == 0 && w.Errors == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("gateway=%+v worker=%+v", g, w)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
