package main

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

const body = "parallel benchmark"

type delivery struct {
	mu            sync.Mutex
	op, author    string
	seen          []bool
	remaining     int
	first, ack    contracts.Message
	started       time.Time
	lag, rpc, all time.Duration
	done          chan struct{}
	err           error
}

type monitor struct {
	history    bool
	entries    []delivery
	pending    chan struct{}
	byID       map[string]*delivery
	unexpected atomic.Int64
}

func newMonitor(p plan, prefix string) *monitor {
	m := &monitor{entries: make([]delivery, p.Operations), byID: make(map[string]*delivery, p.Operations)}
	if p.Workload == "history" {
		m.history = true
		return m
	}
	if p.Window > 0 {
		m.pending = make(chan struct{}, p.Window)
	}
	for i := range p.Operations {
		d := &m.entries[i]
		d.op = fmt.Sprintf("%s-%06d", prefix, i)
		d.author = user(i % p.Clients)
		d.seen = make([]bool, p.Clients)
		d.remaining = p.Clients
		d.done = make(chan struct{})
		m.byID[d.op] = d
	}
	return m
}

func (m *monitor) receive(client int, msg contracts.Message) {
	d := m.byID[msg.OperationID]
	if d == nil {
		m.unexpected.Add(1)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.seen[client] || d.started.IsZero() {
		d.err = fmt.Errorf("duplicate or premature delivery to %d", client)
		return
	}
	if d.remaining == len(d.seen) {
		d.first = msg
	}
	if msg != d.first || msg.ID < 1 || msg.Author != d.author || msg.Body != body {
		d.err = fmt.Errorf("incorrect event on client %d", client)
	}
	d.seen[client] = true
	d.remaining--
	if d.remaining == 0 {
		d.all = time.Since(d.started)
		close(d.done)
		if m.pending != nil {
			<-m.pending
		}
	}
}

func (m *monitor) run(parent context.Context, i int, c *testkit.Client, due time.Time, scheduled bool) error {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	d := &m.entries[i]
	q := contracts.SendRequest{Operation: contracts.Operation{OperationID: d.op}, Text: contracts.Text{Body: body}}
	if m.pending != nil {
		select {
		case m.pending <- struct{}{}:
		case <-ctx.Done():
			return fmt.Errorf("delivery window: %w", ctx.Err())
		}
	}
	d.mu.Lock()
	d.started = time.Now()
	if scheduled {
		d.lag = d.started.Sub(due)
	}
	d.mu.Unlock()
	if m.history {
		var page contracts.History
		err := c.Chat().HistoryContext(ctx, &contracts.HistoryRequest{}, &page)
		d.rpc = time.Since(d.started)
		d.all = d.rpc
		if err != nil {
			return fmt.Errorf("history %d: %w", i, err)
		}
		if len(page.Messages) != 100 {
			return fmt.Errorf("history %d: got %d records", i, len(page.Messages))
		}
		author := user(0)
		for j, msg := range page.Messages {
			if msg.ID != j+1 || msg.Author != author || msg.Body != body {
				return fmt.Errorf("history %d invalid row %d", i, j)
			}
		}
		return nil
	}
	err := c.Chat().SendContext(ctx, &q, &d.ack)
	d.rpc = time.Since(d.started)
	if err != nil {
		return fmt.Errorf("send %d: %w", i, err)
	}
	if m.pending != nil {
		return nil
	}
	return d.wait(ctx, i)
}

func (m *monitor) drain(ctx context.Context) error {
	if m.history {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for i := range m.entries {
		if err := m.entries[i].wait(ctx, i); err != nil {
			return err
		}
	}
	return nil
}

func (d *delivery) wait(ctx context.Context, i int) error {
	select {
	case <-d.done:
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.err != nil {
			return d.err
		}
		if d.ack != d.first {
			return fmt.Errorf("ack and event differ for %d", i)
		}
		return nil
	case <-ctx.Done():
		d.mu.Lock()
		defer d.mu.Unlock()
		return fmt.Errorf("send %d missing %d deliveries: %w", i, d.remaining, ctx.Err())
	}
}

func (m *monitor) finish(r *result) error {
	if n := m.unexpected.Load(); n != 0 {
		return fmt.Errorf("got %d unexpected events", n)
	}
	samples := make([]time.Duration, r.Operations)
	lag := make([]time.Duration, r.Operations)
	all := make([]time.Duration, r.Operations)
	scheduled := make([]time.Duration, r.Operations)
	ids := make(map[int]bool, r.Operations)
	for i := range m.entries {
		d := &m.entries[i]
		d.mu.Lock()
		err, remaining, id := d.err, d.remaining, d.first.ID
		samples[i], lag[i], all[i], scheduled[i] = d.rpc, d.lag, d.all, d.lag+d.all
		d.mu.Unlock()
		if err != nil {
			return fmt.Errorf("send %d: %w", i, err)
		}
		if m.history {
			r.HistoryRecords += 100
			continue
		}
		if remaining != 0 || id <= 0 || ids[id] {
			return fmt.Errorf("incomplete or repeated message %d", i)
		}
		ids[id] = true
		r.Deliveries += r.Clients - remaining
	}
	r.OpsPerSec = float64(r.Operations) / r.Seconds
	r.P50RPC = percentile(samples, 50)
	r.P95RPC = percentile(samples, 95)
	r.P95All = percentile(all, 95)
	r.P99All = percentile(all, 99)
	r.P95StartLag = percentile(lag, 95)
	r.P95ScheduledAll = percentile(scheduled, 95)
	return nil
}
