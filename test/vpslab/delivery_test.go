package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull_example/contracts"
)

func TestDeliveryAudit(t *testing.T) {
	for _, tc := range []struct{ name, reason string }{
		{"good", ""}, {"duplicate", "duplicate"}, {"wrong body", "incorrect event"}, {"unexpected", "unexpected"},
		{"different ack", "ack and event"}, {"missing", "missing"}, {"repeated id", "repeated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := result{plan: plan{Clients: 4, Operations: 2}, Seconds: 1}
			m := newMonitor(r.plan, "run")
			for i := range m.entries {
				e := &m.entries[i]
				e.started = time.Now()
				e.ack = contracts.Message{ID: i + 1, Body: body, Author: e.author, OperationID: e.op}
				if tc.name == "repeated id" {
					e.ack.ID = 1
				}
				var wg sync.WaitGroup
				for j := range r.Clients {
					if tc.name == "missing" && j == 3 {
						continue
					}
					wg.Go(func() {
						v := e.ack
						if tc.name == "wrong body" && j == 2 {
							v.Body = "other"
						}
						m.receive(j, v)
					})
				}
				wg.Wait()
				switch tc.name {
				case "duplicate":
					m.receive(0, e.ack)
				case "different ack":
					e.ack.ID++
				case "unexpected":
					m.receive(0, contracts.Message{})
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.name == "missing" {
				cancel()
			}
			err := m.drain(ctx)
			if err == nil {
				err = m.finish(&r)
			}
			if tc.reason == "" {
				if err != nil || r.Deliveries != r.Clients*r.Operations || r.OpsPerSec != 2 {
					t.Fatalf("%+v, %v", r, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("expected %q, got %v", tc.reason, err)
			}
		})
	}
}

func TestLinkAudit(t *testing.T) {
	p := plan{Nodes: 1, Operations: 20}
	before := state{Clients: map[string]link{"c": {Channel: "ws", Epoch: 1}}, Nodes: map[string]node{"n": {link{Channel: "quic", Epoch: 2}, "s", 9}}}
	after := state{Clients: map[string]link{"c": {Channel: "ws", Epoch: 1}}, Nodes: map[string]node{"n": {link{Channel: "quic", Epoch: 2}, "s", 29}}}
	calls, err := p.calls(before, after)
	if err != nil || calls["n"] != 20 {
		t.Fatal(calls, err)
	}
	after.Clients["c"] = link{Channel: "ws", Epoch: 3}
	if _, err = p.calls(before, after); err == nil {
		t.Fatal("missed client migration")
	}
	after.Clients = before.Clients
	for _, v := range []node{{link{Channel: "quic", Epoch: 3}, "s", 29}, {link{Channel: "quic", Epoch: 2}, "other", 29}, {link{Channel: "quic", Epoch: 2}, "s", 30}, {link{Channel: "quic", Epoch: 2}, "s", 9}} {
		after.Nodes["n"] = v
		if _, err = p.calls(before, after); err == nil {
			t.Fatalf("accepted %+v", v)
		}
	}
}

func TestPercentileNearestRank(t *testing.T) {
	var times []time.Duration
	for i := 100; i > 0; i-- {
		times = append(times, time.Duration(i)*time.Millisecond)
	}
	if percentile(times, 95) != 95 || percentile(times, 99) != 99 {
		t.Fatal("unexpected percentile")
	}
}
