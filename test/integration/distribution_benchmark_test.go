package integration

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/v-grabko1999/seagull-rpc/channel"
	channelimpl "github.com/v-grabko1999/seagull-rpc/channel/seagull"
	rpcclient "github.com/v-grabko1999/seagull-rpc/client"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	rpcserver "github.com/v-grabko1999/seagull-rpc/server"
	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

// Only the benchmark process is sampled. The Linux implementation uses
// getrusage. Latencies include validation of the result, never fixture setup.
var benchCPU = func() int64 { return -1 }

func quietBenchmark(b *testing.B) {
	prev := log.Writer()
	log.SetOutput(io.Discard)
	b.Cleanup(func() { log.SetOutput(prev) })
}

// One client RPC has two logical transfers and one more pair per
// delegated root. Business policy and SQLite calls stay local.
// Async notifications, control, FIN and data frames are not RPC legs.
func measureRPC(b *testing.B, calls func() executions, want executions, services int, call func() error) {
	b.Helper()
	if err := call(); err != nil {
		b.Fatal("warmup", err)
	}
	before := calls()
	samples := make([]int64, min(1_000_000, b.N))
	var total, peak int64
	b.ReportAllocs()
	b.ResetTimer()
	cpu0 := benchCPU()
	start := time.Now()
	for n := 0; n < b.N; n++ {
		t := time.Now()
		err := call()
		ns := time.Since(t).Nanoseconds()
		if err != nil {
			b.Fatalf("call %d: %v", n, err)
		}
		if n < len(samples) {
			samples[n] = ns
		}
		peak = max(peak, ns)
		total += ns
	}
	elapsed := time.Since(start)
	cpu := benchCPU() - cpu0
	b.StopTimer()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	after := calls()
	got := executions{after.video - before.video, after.chat - before.chat}
	if got.video != uint64(b.N)*want.video || got.chat != uint64(b.N)*want.chat {
		b.Fatalf("wrong placement %+v, want %+v / op", got, want)
	}
	remote := float64(got.video+got.chat) / float64(b.N)
	slices.Sort(samples)
	for _, pct := range []int{50, 95, 99} {
		b.ReportMetric(float64(samples[(len(samples)*pct+99)/100-1]), fmt.Sprintf("p%d-ns", pct))
	}
	b.ReportMetric(float64(b.N)/elapsed.Seconds(), "RPC/s")
	b.ReportMetric(float64(total)/float64(b.N), "avg-ns")
	b.ReportMetric(float64(peak), "max-ns")
	b.ReportMetric(float64(mem.HeapAlloc), "heap-B")
	b.ReportMetric(float64(runtime.NumGoroutine()), "goroutines")
	if cpu0 >= 0 && cpu >= 0 {
		b.ReportMetric(float64(cpu)/float64(b.N), "cpu-ns/op")
	}
	b.ReportMetric(0, "errors")
	b.ReportMetric(2+2*remote, "hops/op")
	b.ReportMetric(float64(services)-remote, "local/op")
	b.ReportMetric(remote, "remote/op")
}

type chatBench struct {
	*demoCluster
	member, guest *testkit.Client
	route         executions
	verify        func()
}

func setupChatBench(b *testing.B, mode string) *chatBench {
	d := benchCluster(b, mode == "mono", false)
	c := d.dial(b, "Lada", nil)
	f := &chatBench{demoCluster: d, member: c, guest: d.dial(b, "", nil)}
	for i := 0; i < 16; i++ {
		if _, err := c.Post(strings.Repeat("s", 128)); err != nil {
			b.Fatal(err)
		}
	}
	switch mode {
	case "mono", "idle":
	case "video":
		d.join(b, "a", 4, "video")
	case "chat", "separate", "replicas":
		d.join(b, "c", 4, "chat")
		if mode == "separate" {
			d.join(b, "a", 4, "video")
		}
		if mode == "replicas" {
			d.join(b, "c2", 4, "chat")
		}
		f.route.chat = 1
	case "both":
		d.join(b, "both", 1, "chat-video")
		f.route.chat = 1
	case "busy":
		d.join(b, "both", 1, "chat-video")
		d.stableLinks(b, 1)()
		hold, err := c.Conn.OpenStream(b.Context(), "Chat.Export", struct{}{})
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { hold.Close() })
		if d.cfg.Gateway.Nodes()["both"].Busy != 1 {
			b.Fatal("worker not saturated")
		}
	default:
		b.Fatal("unknown placement", mode)
	}
	nodes := 0
	if d.cfg.Gateway != nil {
		nodes = len(d.cfg.Gateway.Nodes())
	}
	f.verify = d.stableLinks(b, nodes)
	return f
}

func (f *chatBench) send(b *testing.B) {
	body := strings.Repeat("p", 128)
	measureRPC(b, f.calls, f.route, 1, func() error {
		m, err := f.member.Post(body)
		if err == nil && (m.ID <= 16 || m.Author != "Lada" || m.Body != body) {
			return errors.New("invalid message")
		}
		return err
	})
}

func BenchmarkChatPlacement(b *testing.B) {
	quietBenchmark(b)
	for _, mode := range []string{"mono", "idle", "video", "chat", "separate", "both", "replicas", "busy"} {
		b.Run(mode, func(b *testing.B) {
			f := setupChatBench(b, mode)
			defer f.verify()
			readRoute := executions{chat: f.route.chat}
			b.Run("History16", func(b *testing.B) {
				measureRPC(b, f.calls, readRoute, 1, func() error {
					var out contracts.History
					err := f.member.Chat().History(&contracts.HistoryRequest{}, &out)
					if err == nil && len(out.Messages) != 16 {
						return errors.New("invalid history")
					}
					return err
				})
			})
			b.Run("Guest", func(b *testing.B) {
				measureRPC(b, f.calls, executions{}, 0, func() error {
					err := f.guest.Conn.Call(b.Context(), "Chat.History", struct{}{}, &contracts.History{})
					var denied *rpc.Error
					if !errors.As(err, &denied) || denied.Code != 401 {
						return fmt.Errorf("want 401, got %v", err)
					}
					return nil
				})
			})
			b.Run("Export16", func(b *testing.B) {
				measureRPC(b, f.calls, readRoute, 1, func() error {
					stream, err := f.member.Conn.OpenStream(b.Context(), "VirtualChat.Export", struct{}{})
					if err != nil {
						return err
					}
					defer stream.Close()
					var out contracts.ChatExportResponse
					if err := stream.Result(&out); err != nil {
						return err
					}
					if out.Count != 16 {
						return errors.New("short export")
					}
					return nil
				})
			})
			b.Run("Send128", f.send)
		})
	}
}

// A real SDK sampler records spans without retaining or exporting them.
// The comparison measures instrumentation only, not a collector or I/O.
func BenchmarkTracing(b *testing.B) {
	quietBenchmark(b)
	old := otel.GetTracerProvider()
	b.Cleanup(func() { otel.SetTracerProvider(old) })
	for _, mode := range []string{"mono", "separate"} {
		b.Run(mode, func(b *testing.B) {
			f := setupChatBench(b, mode)
			defer f.verify()
			b.Run("disabled", func(b *testing.B) {
				otel.SetTracerProvider(noop.NewTracerProvider())
				f.send(b)
			})
			b.Run("recording", func(b *testing.B) {
				provider := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()))
				otel.SetTracerProvider(provider)
				b.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
				f.send(b)
			})
		})
	}
}

// A loopback listener for matched microbenchmarks and failure injection.
func policyListener(b testing.TB, makeRegistry func(*rpcserver.Server) *rpc.Registry, guards ...contracts.Access) (rpcclient.Config, func() channel.Dialer) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		b.Fatal(err)
	}
	p := channelimpl.NewServer(channelimpl.ServerConfig{SignPriv: key, KeyID: "perf"})
	bus, err := rpcserver.New(nil, p)
	if err != nil {
		b.Fatal(err)
	}
	host := httptest.NewServer(p.Handle())
	b.Cleanup(host.Close)
	b.Cleanup(func() { bus.Close() })
	if err := bus.Start(b.Context(), rpcserver.Config{Registry: makeRegistry(bus), Authorize: func(ctx context.Context, _ []byte) (rpcserver.Authorization, error) {
		if len(guards) > 0 {
			ctx = contracts.WithAccess(ctx, guards[0])
		}
		return rpcserver.Authorization{Context: ctx, Principal: channel.Principal{ID: "perf"}}, nil
	}}); err != nil {
		b.Fatal(err)
	}
	return rpcclient.Config{}, func() channel.Dialer {
		return channelimpl.NewClient(channelimpl.ClientConfig{URL: "ws" + strings.TrimPrefix(host.URL, "http"), Upgrade: "ws", SignPub: pub, KeyID: "perf"})
	}
}
