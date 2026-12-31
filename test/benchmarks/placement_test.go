// Package measurement runs the same business operation against RPC generations.
// Its imports and public RPC calls deliberately work on the original transport.
// Only the G2-specific setup in testdata is installed in the G2 build.
package measurement

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull-rpc/channel"
	"github.com/v-grabko1999/seagull-rpc/channel/seagull"
	"github.com/v-grabko1999/seagull-rpc/client"
	"github.com/v-grabko1999/seagull-rpc/cluster"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull-rpc/server"
	"github.com/v-grabko1999/seagull_example/internal/modules/room"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
	"github.com/v-grabko1999/seagull_example/internal/storages/db_sql"
)

const (
	author  = "tester"
	grant   = "isolated-test-grant"
	method  = "Chat.Send"
	version = "measurement/1"
)

type send struct{ OperationID, Body string }
type message = room.Message
type store struct {
	db       *dbsql.DB
	mu       sync.Mutex
	receipts map[string]message
}

func fail(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Seed outside the timer. Both storage variants enforce the same immutable
// login, idempotency and message shape. No browser, fan-out or reply cache.
func open(t testing.TB, path string, node bool) *store {
	s := &store{}
	if path == "" {
		s.receipts = map[string]message{}
		return s
	}
	ctx := t.Context()
	var err error
	if node {
		s.db, err = dbsql.OpenNode(ctx, path)
	} else {
		s.db, err = dbsql.Open(ctx, path)
	}
	fail(t, err)
	t.Cleanup(func() { fail(t, s.db.Close()) })
	if !node {
		u := users.New(s.db)
		fail(t, u.Register(ctx, author, "local-test-only"))
		login, _, err := u.Issue(ctx, author)
		fail(t, err)
		fail(t, u.Activate(ctx, grant, login, "test-session", login.Expires))
	}
	return s
}
func (s *store) check(ctx context.Context) error {
	if s.db == nil {
		return ctx.Err()
	}
	ok, err := s.db.Active(ctx, grant, author)
	if err != nil {
		return err
	}
	if !ok {
		return room.ErrInactiveGrant
	}
	return nil
}
func (s *store) write(r rpc.Request, q *send, m *message) error {
	if len(q.Body) != 128 || q.OperationID == "" {
		return errors.New("invalid operation")
	}
	if s.db != nil {
		var err error
		*m, _, err = s.db.AddMessage(r, grant, author, q.OperationID, q.Body)
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.receipts[q.OperationID]; ok {
		if old.Body != q.Body {
			return room.ErrOperationConflict
		}
		*m = old
		return nil
	}
	*m = message{ID: len(s.receipts) + 1, Author: author, OperationID: q.OperationID, Body: q.Body, Time: time.Now().UnixMilli()}
	s.receipts[q.OperationID] = *m
	return nil
}
func (s *store) post(r rpc.Request, q *send, m *message) error {
	if err := s.check(r); err != nil {
		return err
	}
	return s.write(r, q, m)
}

type handler func(rpc.Request, *send, *message) error

func chat(fn handler) rpc.Service {
	return rpc.ServiceFunc(func(reg *rpc.Registry) { rpc.Bind(reg, method, fn) })
}

type fixture struct {
	public       *rpc.Registry
	g            *cluster.Gateway
	server, node *store
	callbacks    atomic.Uint64
}
type placement struct {
	name             string
	roots, callbacks int
	setup            func(testing.TB, *fixture)
}

func listener(t testing.TB, principal string, registry func(*server.Server) *rpc.Registry) (client.Config, channel.Dialer) {
	pub, key, err := ed25519.GenerateKey(nil)
	fail(t, err)
	p := seagull.NewServer(seagull.ServerConfig{SignPriv: key, KeyID: "matched"})
	bus, err := server.New(nil, p)
	fail(t, err)
	srv := httptest.NewServer(p.Handle())
	t.Cleanup(srv.Close)
	t.Cleanup(func() { fail(t, bus.Close()) })
	fail(t, bus.Start(t.Context(), server.Config{Registry: registry(bus), Authorize: func(context.Context, []byte) (server.Authorization, error) {
		return server.Authorization{Principal: channel.Principal{ID: principal}}, nil
	}}))
	return client.Config{}, seagull.NewClient(seagull.ClientConfig{URL: "ws" + strings.TrimPrefix(srv.URL, "http"), Upgrade: "ws", SignPub: pub, KeyID: "matched"})
}
func (f *fixture) worker(t testing.TB, id string, svc rpc.Service, bind func(*rpc.Registry)) {
	cfg, p := listener(t, id, func(bus *server.Server) *rpc.Registry {
		reg := f.g.Control(bus, func(who, name string) bool { return id == who && name == id })
		if bind != nil {
			bind(reg)
		}
		return reg
	})
	c, err := cluster.NewWorker(version, 4, svc).Connect(t.Context(), cfg, p)
	fail(t, err)
	t.Cleanup(func() { fail(t, c.Close()) })
}

var modes = []placement{
	{"mono", 0, 0, func(t testing.TB, f *fixture) { f.public.RegisterService(chat(f.server.post)) }},
	{"local-tree", 1, 0, func(t testing.TB, f *fixture) {
		f.g = cluster.New(version, f.public)
		f.g.Register(chat(f.server.post), cluster.Access{})
		f.worker(t, "Chat", chat(f.node.post), nil)
	}},
}
var readCPU = func() int64 { return -1 }

func BenchmarkMatched(b *testing.B) {
	prev := log.Writer()
	log.SetOutput(io.Discard)
	b.Cleanup(func() { log.SetOutput(prev) })
	for _, data := range []string{"ram", "sqlite"} {
		for _, mode := range modes {
			b.Run(data+"/"+mode.name, func(b *testing.B) {
				var path string
				if data == "sqlite" {
					path = filepath.Join(b.TempDir(), "room.db")
				}
				f := &fixture{server: open(b, path, false), public: rpc.NewRegistry()}
				if mode.name == "local-tree" {
					f.node = open(b, path, true)
				}
				mode.setup(b, f)
				cfg, p := listener(b, "user", func(*server.Server) *rpc.Registry { return f.public })
				c, err := client.New(p)
				fail(b, err)
				b.Cleanup(func() { fail(b, c.Close()) })
				fail(b, c.Start(b.Context(), cfg))
				body := strings.Repeat("s", 128)
				samples := make([]int64, min(b.N, 1000000))
				b.ReportAllocs()
				b.ResetTimer()
				cpu := readCPU()
				start := time.Now()
				for i := 0; i < b.N; i++ {
					then := time.Now()
					q := send{OperationID: strconv.Itoa(i), Body: body}
					var out message
					err := c.Call(b.Context(), method, q, &out)
					if err != nil || out.Author != author || out.ID != i+1 || out.OperationID != q.OperationID || out.Body != q.Body {
						b.Fatalf("invalid result %d: %v %v", i, out, err)
					}
					if i < len(samples) {
						samples[i] = time.Since(then).Nanoseconds()
					}
				}
				elapsed := time.Since(start)
				used := readCPU() - cpu
				b.StopTimer()
				var remote uint64
				if f.g != nil {
					for _, n := range f.g.Nodes() {
						remote += n.Calls
					}
				}
				cb := f.callbacks.Load()
				if remote != uint64(b.N*mode.roots) || cb != uint64(b.N*mode.callbacks) {
					b.Fatalf("placement: %d roots, %d callbacks", remote, cb)
				}
				b.ReportMetric(2+2*float64(remote+cb)/float64(b.N), "hops/op")
				b.ReportMetric(float64(cb)/float64(b.N), "callbacks/op")
				b.ReportMetric(float64(b.N)/elapsed.Seconds(), "RPC/s")
				if cpu >= 0 {
					b.ReportMetric(float64(used)/float64(b.N), "cpu-ns/op")
				}
				var mem runtime.MemStats
				runtime.ReadMemStats(&mem)
				b.ReportMetric(float64(mem.HeapAlloc), "heap-B")
				b.ReportMetric(float64(runtime.NumGoroutine()), "goroutines")
				slices.Sort(samples)
				for _, n := range []int{50, 95, 99} {
					b.ReportMetric(float64(samples[(n*len(samples)+99)/100-1]), fmt.Sprintf("p%d-ns", n))
				}
				count := 0
				for _, s := range []*store{f.server, f.node} {
					if s != nil && s.db != nil {
						count += s.db.Stats().OpenConnections
					}
				}
				b.ReportMetric(float64(count), "db-conns")
				if f.server.db != nil {
					fail(b, f.server.db.IntegrityCheck(b.Context()))
				}
			})
		}
	}
}
