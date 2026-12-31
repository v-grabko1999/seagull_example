package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"runtime/pprof"
	"sync"
	"time"

	"github.com/v-grabko1999/seagull-rpc/telemetry"
	"github.com/v-grabko1999/seagull_example/internal/modules/room"
	"github.com/v-grabko1999/seagull_example/internal/service"
)

// A short-lived provider for a single measurement window. Collect only
// method totals. Endpoint identities and fault text never go in a profile.
type meter struct {
	mu      sync.Mutex
	methods map[string]timing
	pool    func() sql.DBStats
}
type timing struct {
	Calls, Errors         uint64
	TotalNS, MinNS, MaxNS time.Duration
}

func (m *meter) add(key string, d time.Duration, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.methods == nil {
		return
	}
	v := m.methods[key]
	if v.Calls == 0 || v.MinNS > d {
		v.MinNS = d
	}
	v.MaxNS = max(v.MaxNS, d)
	v.TotalNS += d
	v.Calls++
	if !ok {
		v.Errors++
	}
	m.methods[key] = v
}
func (m *meter) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.methods = make(map[string]timing)
}

// Keep an explicitly configured provider (including the developer inspector)
// active while counting only incoming application RPCs in this process.
type meterProvider struct {
	base  telemetry.Provider
	meter *meter
}

func (p meterProvider) Telemetry(name string) telemetry.Telemetry {
	if name != "rpc" {
		return p.base.Telemetry(name)
	}
	return meterTelemetry{base: telemetry.FromContext(context.Background()).Telemetry(name), meter: p.meter, service: name}
}
func (p meterProvider) Logger(name string) telemetry.Logger { return p.base.Logger(name) }

type meterTelemetry struct {
	base    telemetry.Telemetry
	meter   *meter
	service string
}

func (t meterTelemetry) Start(ctx context.Context, method string, attrs ...slog.Attr) (context.Context, telemetry.Span) {
	ctx, base := t.base.Start(ctx, method, attrs...)
	if t.service != "rpc" {
		return ctx, base
	}
	var side, kind string
	for _, attr := range attrs {
		switch attr.Key {
		case "seagull.side":
			side = attr.Value.String()
		case "span.kind":
			kind = attr.Value.String()
		}
	}
	if kind != "server" || side != "server" && side != "node" {
		return ctx, base
	}
	return ctx, &meterSpan{base: base, meter: t.meter, method: method, start: time.Now()}
}
func (t meterTelemetry) Record(ctx context.Context, measurement telemetry.Measurement) {
	t.base.Record(ctx, measurement)
}
func (t meterTelemetry) Counter(name string) telemetry.Counter        { return t.base.Counter(name) }
func (t meterTelemetry) Capture(ctx context.Context) telemetry.Origin { return t.base.Capture(ctx) }

type meterSpan struct {
	base   telemetry.Span
	meter  *meter
	method string
	start  time.Time
	mu     sync.Mutex
	failed bool
	once   sync.Once
}

func (s *meterSpan) Error(err error) {
	s.mu.Lock()
	s.failed = true
	s.mu.Unlock()
	s.base.Error(err)
}
func (s *meterSpan) End() {
	s.once.Do(func() {
		s.mu.Lock()
		ok := !s.failed
		s.mu.Unlock()
		s.meter.add(s.method, time.Since(s.start), ok)
		s.base.End()
	})
}

// Measure the time spent inside the application's existing store, including
// the connection pool and round trips. These totals are inclusive of SQL.
type measuredStore struct {
	service.Store
	meter *meter
}

func (s measuredStore) Active(ctx context.Context, id, name string) (bool, error) {
	t := time.Now()
	ok, err := s.Store.Active(ctx, id, name)
	s.meter.add("store.Active", time.Since(t), err == nil)
	return ok, err
}
func (s measuredStore) AddMessage(ctx context.Context, grant, user, op, body string) (room.Message, bool, error) {
	t := time.Now()
	msg, added, err := s.Store.AddMessage(ctx, grant, user, op, body)
	s.meter.add("store.AddMessage", time.Since(t), err == nil)
	return msg, added, err
}
func (s measuredStore) RoomMessages(ctx context.Context, after, limit int, history bool) ([]room.Message, error) {
	t := time.Now()
	page, err := s.Store.RoomMessages(ctx, after, limit, history)
	key := "store.Since"
	if history {
		key = "store.History"
	}
	s.meter.add(key, time.Since(t), err == nil)
	return page, err
}

type profileResult struct {
	PoolWaitNS              time.Duration
	PoolWaitCount           int64
	CPU, BaseAlloc, Alloc   []byte
	AllocBytes, Mallocs, GC uint64
	Methods                 map[string]timing
}

func allocProfile() []byte {
	// The heap sampling epoch can lag by up to two GCs. Flush it outside
	// the measured window. TotalAlloc/Mallocs below are exact process deltas.
	runtime.GC()
	runtime.GC()
	var b bytes.Buffer
	if err := pprof.Lookup("allocs").WriteTo(&b, 0); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// Workers only establish outbound application connections. The host reads
// profiles over virtio-serial, outside the simulated network.
func profiling(ctx context.Context) (*meter, error) {
	port, err := os.OpenFile("/dev/vport0p1", os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m := new(meter)
	go func() {
		defer port.Close()
		in, out := json.NewDecoder(port), json.NewEncoder(port)
		var before, after runtime.MemStats
		var pool sql.DBStats
		var result profileResult
		var cpu bytes.Buffer
		for {
			var cmd string
			if err := in.Decode(&cmd); err != nil {
				return
			}
			switch cmd {
			case "start":
				result = profileResult{BaseAlloc: allocProfile()}
				m.reset()
				cpu = bytes.Buffer{}
				if err := pprof.StartCPUProfile(&cpu); err != nil {
					fmt.Fprintln(os.Stderr, err)
					return
				}
				m.mu.Lock()
				pool = m.pool()
				m.mu.Unlock()
				runtime.ReadMemStats(&before)
				if err := out.Encode("ready"); err != nil {
					return
				}
			case "stop":
				runtime.ReadMemStats(&after)
				m.mu.Lock()
				result.Methods, m.methods = m.methods, nil
				stats := m.pool()
				result.PoolWaitNS = stats.WaitDuration - pool.WaitDuration
				result.PoolWaitCount = stats.WaitCount - pool.WaitCount
				m.mu.Unlock()
				pprof.StopCPUProfile()
				result.AllocBytes = after.TotalAlloc - before.TotalAlloc
				result.Mallocs = after.Mallocs - before.Mallocs
				result.GC = uint64(after.NumGC - before.NumGC)
				result.CPU = cpu.Bytes()
				result.Alloc = allocProfile()
				if err := out.Encode(result); err != nil {
					return
				}
				result = profileResult{}
			default:
				return
			}
		}
	}()
	return m, nil
}
