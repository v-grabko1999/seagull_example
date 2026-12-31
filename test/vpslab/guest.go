package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	seagullchannel "github.com/v-grabko1999/seagull-rpc/channel/seagull"
	"github.com/v-grabko1999/seagull-rpc/cluster"
	"github.com/v-grabko1999/seagull-rpc/cluster/nodehost"
	nodeseagull "github.com/v-grabko1999/seagull-rpc/cluster/nodehost/seagull"
	"github.com/v-grabko1999/seagull-rpc/dev"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	rpcserver "github.com/v-grabko1999/seagull-rpc/server"
	"github.com/v-grabko1999/seagull-rpc/telemetry"
	api "github.com/v-grabko1999/seagull_example/internal/generated/server"
	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/internal/service"
	"github.com/v-grabko1999/seagull_example/test/vpslab/internal/postgres"
)

type link struct {
	Compression rpc.CompressionStat
	Channel     string
	Epoch       uint64
}
type node struct {
	link
	Session string
	Calls   uint64
}
type state struct {
	Routing string
	Clients map[string]link
	Nodes   map[string]node
}
type sessions struct {
	sync.Mutex
	current map[string]*rpcserver.Session
}

func (s *sessions) track(c *rpcserver.Session) {
	id := c.ID()
	s.Lock()
	s.current[id] = c
	s.Unlock()
	context.AfterFunc(c.Context(), func() {
		s.Lock()
		if s.current[id] == c {
			delete(s.current, id)
		}
		s.Unlock()
	})
}

func (s *sessions) snapshot(app *api.Application, routing string) state {
	result := state{Routing: routing, Clients: map[string]link{}, Nodes: map[string]node{}}
	s.Lock()
	for id, c := range s.current {
		if c.Context().Err() != nil {
			continue
		}
		status := c.Stats()
		result.Clients[id] = link{Channel: status.Transport, Epoch: status.Epoch, Compression: c.Endpoint().CompressionStats()}
	}
	s.Unlock()
	if app.Gateway != nil {
		for id, n := range app.Gateway.Nodes() {
			result.Nodes[id] = node{link{Channel: n.Transport, Epoch: n.TransportEpoch, Compression: n.Compression}, n.SessionID, n.CallsByService["Chat"]}
		}
	}
	return result
}

func factory(ctx context.Context, mon *meter) (*service.Factory, error) {
	dsn, err := connection("/")
	if err != nil {
		return nil, err
	}
	addresses, err := replicas("/")
	if err != nil {
		return nil, err
	}
	var readers []string
	for _, addr := range addresses {
		d, err := dsnFor("/", addr)
		if err != nil {
			return nil, err
		}
		readers = append(readers, d)
	}
	pool, err := postgres.Open(ctx, dsn, readers...)
	if err != nil {
		return nil, err
	}
	if mon != nil {
		mon.mu.Lock()
		mon.pool = pool.PrimaryStats
		mon.mu.Unlock()
		return service.WithStore(measuredStore{pool, mon})
	}
	return service.WithStore(pool)
}

func gateway(ctx context.Context, routing string) (err error) {
	var monitor *dev.Runtime
	if raw, e := os.ReadFile("/dev-sample"); e == nil {
		rate, e := strconv.ParseFloat(string(raw), 64)
		if e != nil {
			return e
		}
		monitor, err = dev.Start(ctx, 0, dev.Sample(rate))
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, monitor.Close()) }()
		ctx = monitor.Context()
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	if routing != "user" && routing != "room" && routing != "local" {
		return errors.New("unknown routing")
	}
	mon, err := profiling(ctx)
	if err != nil {
		return err
	}
	if mon != nil {
		ctx = telemetry.WithProvider(ctx, meterProvider{base: telemetry.FromContext(ctx), meter: mon})
	}
	compression, err := seagullchannel.LoadCompression(os.DirFS("/"), "compression.json")
	if err != nil {
		return err
	}
	f, err := factory(ctx, mon)
	if err != nil {
		return err
	}
	active := sessions{current: make(map[string]*rpcserver.Session)}
	opts := server.Options{Compression: &compression, Local: routing == "local", ByUser: routing == "user", Dir: "/authority", OnSession: active.track}
	handler, app, closeApp, err := server.StartWithFactory(ctx, nil, f, opts)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeApp()) }()
	mux := http.NewServeMux()
	mux.Handle("/", handler)
	if monitor != nil {
		// The UI stays on guest loopback. Only the load generator on the
		// isolated bridge may start a measurement or retrieve aggregate counters.
		control := func(w http.ResponseWriter, r *http.Request) {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil || host != "192.0.2.1" {
				http.Error(w, "test network only", http.StatusForbidden)
				return
			}
			if r.Method == "POST" {
				monitor.ResetMetrics()
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(monitor.Metrics())
		}
		mux.HandleFunc("POST /lab/reset", control)
		mux.HandleFunc("GET /lab/stages", control)
	}
	mux.HandleFunc("GET /lab/state", func(w http.ResponseWriter, r *http.Request) {
		host, _, e := net.SplitHostPort(r.RemoteAddr)
		if e != nil || host != "192.0.2.1" {
			http.Error(w, "test network only", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(active.snapshot(app, routing))
	})
	srv := http.Server{Addr: "192.0.2.3:8787", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	done := make(chan error, 1)
	listener, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return err
	}
	if monitor != nil {
		listener = monitor.Listener(listener)
	}
	go func() { done <- srv.ServeTLS(listener, "/lab.crt", "/lab.key") }()
	select {
	case err = <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}

func worker(ctx context.Context, channel string) (err error) {
	cred, err := nodehost.Read("/node.json")
	if err != nil {
		return err
	}
	if cred.Profile != "chat" {
		return errors.New("expected chat profile")
	}
	cfg, providers, err := nodeseagull.SettingsFor(gatewayURL, cred, channel)
	if err != nil {
		return err
	}
	mon, err := profiling(ctx)
	if err != nil {
		return err
	}
	if mon != nil {
		ctx = telemetry.WithProvider(ctx, meterProvider{base: telemetry.FromContext(ctx), meter: mon})
	}
	f, err := factory(ctx, mon)
	if err != nil {
		return err
	}
	services, closeWorker, err := api.BuildNodeChat(ctx, f)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeWorker()) }()
	w := cluster.NewWorker(api.ApplicationVersion, 8, services...)
	err = w.Run(ctx, cfg, providers, func(problem error) {
		if problem != nil {
			fmt.Println("SG_RECONNECT", problem)
		} else {
			fmt.Println("SG_JOINED chat")
		}
	})
	if ctx.Err() != nil && errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
