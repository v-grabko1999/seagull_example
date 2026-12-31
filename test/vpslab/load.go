package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	seagullchannel "github.com/v-grabko1999/seagull-rpc/channel/seagull"
	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

type plan struct {
	Compression, DictionaryHash                                string
	NodeCompression, NodeDictionaryHash                        string
	Clients, Operations, Inflight, Rate, Nodes, Warmup, Window int
	Workload, Route, Transport, NodeTransport                  string
}
type result struct {
	plan
	Databases                                                    map[string]dbStats
	Run                                                          string
	Seconds, OpsPerSec                                           float64
	P50RPC, P95RPC, P95All, P99All, P95StartLag, P95ScheduledAll float64
	Deliveries, Rows, HistoryRecords                             int
	Calls                                                        map[string]uint64
}

func dictionaryHash(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func load(ctx context.Context, args []string) error {
	var p plan
	fs := flag.NewFlagSet("load", flag.ContinueOnError)
	dir := fs.String("dir", "", "private directory")
	fs.StringVar(&p.Workload, "workload", "send", "send or history")
	fs.IntVar(&p.Clients, "clients", 100, "room members")
	fs.IntVar(&p.Operations, "ops", 100, "operation count")
	fs.IntVar(&p.Inflight, "inflight", 32, "max outstanding sends")
	fs.IntVar(&p.Window, "window", 128, "limit undelivered messages, 0 waits per writer")
	fs.IntVar(&p.Warmup, "warmup", 0, "untimed sends")
	fs.IntVar(&p.Rate, "rate", 0, "offered ops/s, 0 = closed loop")
	fs.IntVar(&p.Nodes, "nodes", 0, "expected nodes")
	fs.StringVar(&p.Transport, "transport", "ws", "client transport")
	fs.StringVar(&p.NodeTransport, "node-transport", "quic", "node transport")
	fs.StringVar(&p.Route, "route", "local", "routing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	policies, err := seagullchannel.LoadCompression(os.DirFS(*dir), "compression.json")
	if err != nil {
		return err
	}
	p.Compression, p.DictionaryHash = string(policies.Clients.Mode), dictionaryHash(policies.Clients.Dictionary)
	p.NodeCompression, p.NodeDictionaryHash = string(policies.Nodes.Mode), dictionaryHash(policies.Nodes.Dictionary)
	if p.Workload != "send" && p.Workload != "history" {
		return errors.New("unknown workload")
	}
	if p.Clients < 1 || p.Clients > 500 || p.Operations < 1 || p.Operations > 200000 || p.Window < 0 || p.Window > 256 || p.Warmup < 0 || p.Warmup > 10000 || p.Rate < 0 || p.Inflight < 1 || p.Inflight > p.Clients || p.Nodes < 0 || *dir == "" {
		return errors.New("invalid load parameters")
	}
	secret, err := os.ReadFile(filepath.Join(*dir, "login-token"))
	if err != nil {
		return err
	}
	r := result{plan: p, Run: rand.Text()}
	m := newMonitor(p, r.Run)
	var sink atomic.Pointer[monitor]
	sink.Store(m)
	clients := make([]*testkit.Client, p.Clients)
	defer func() {
		for _, c := range clients {
			if c != nil {
				c.Close()
			}
		}
	}()
	connect := func(i int) error {
		c, err := testkit.DialTransport(gatewayURL, func(e testkit.Event) { sink.Load().receive(i, e.Message) }, p.Transport)
		if err != nil {
			return fmt.Errorf("connect %d: %w", i, err)
		}
		clients[i] = c
		profile, err := c.Resume(ticket(string(secret), i))
		if err != nil {
			return fmt.Errorf("resume %d: %w", i, err)
		}
		if profile.Name != user(i) {
			return fmt.Errorf("wrong identity for client %d", i)
		}
		var history contracts.History
		if err = c.Chat().History(&contracts.HistoryRequest{}, &history); err != nil {
			return fmt.Errorf("history %d: %w", i, err)
		}
		if len(history.Messages) != 100 {
			return fmt.Errorf("client %d received %d history records", i, len(history.Messages))
		}
		return nil
	}
	if err = parallel(ctx, p.Clients, 6, func(_ context.Context, i int) error { return connect(i) }); err != nil {
		return err
	}
	before, err := p.await(ctx, clients)
	if err != nil {
		return err
	}
	if p.Warmup != 0 {
		w := result{plan: p, Run: rand.Text()}
		w.Operations = p.Warmup
		warm := newMonitor(w.plan, w.Run)
		sink.Store(warm)
		started := time.Now()
		err = parallel(ctx, w.Operations, p.Inflight, func(ctx context.Context, i int) error {
			return warm.run(ctx, i, clients[i%p.Clients], started, false)
		})
		if err == nil {
			err = warm.drain(ctx)
		}
		w.Seconds = time.Since(started).Seconds()
		if err != nil {
			return fmt.Errorf("warmup: %w", err)
		}
		if err = warm.finish(&w); err != nil {
			return err
		}
		sink.Store(m)
		before, err = p.links(ctx, clients)
		if err != nil {
			return err
		}
	}
	baseline, err := inspect(ctx, *dir, nil, nil)
	if err != nil {
		return err
	}
	// Console barriers let the host sample every VM outside connection setup.
	if err = barrier("READY"); err != nil {
		return err
	}
	start := time.Now()
	err = parallel(ctx, p.Operations, p.Inflight, func(ctx context.Context, i int) error {
		due := start
		if p.Rate > 0 {
			due = due.Add(time.Second * time.Duration(i) / time.Duration(p.Rate))
			if delay := time.Until(due); delay > 0 {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(delay):
				}
			}
		}
		return m.run(ctx, i, clients[i%p.Clients], due, p.Rate > 0)
	})
	if err == nil {
		err = m.drain(ctx)
	}
	r.Seconds = time.Since(start).Seconds()
	if err != nil {
		return err
	}
	if err = barrier("DONE"); err != nil {
		return err
	}
	after, err := p.links(ctx, clients)
	if err != nil {
		return err
	}
	r.Calls, err = p.calls(before, after)
	if err != nil {
		return err
	}
	if r.Databases, err = inspect(ctx, *dir, baseline, &r); err != nil {
		return err
	}
	if err = m.finish(&r); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(r)
}

func barrier(label string) error {
	fmt.Println(label)
	var word string
	if _, err := fmt.Fscan(os.Stdin, &word); err != nil || word != "GO" {
		return fmt.Errorf("host barrier %s: expected GO", label)
	}
	return nil
}

func parallel(parent context.Context, n, limit int, work func(context.Context, int) error) error {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	var wg sync.WaitGroup
	var next atomic.Int64
	for range min(n, limit) {
		wg.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1) - 1)
				if i >= n {
					return
				}
				if err := work(ctx, i); err != nil {
					cancel(err)
					return
				}
			}
		})
	}
	wg.Wait()
	return context.Cause(ctx)
}

func percentile(samples []time.Duration, n int) float64 {
	slices.Sort(samples)
	return float64(samples[(len(samples)*n+99)/100-1]) / float64(time.Millisecond)
}
