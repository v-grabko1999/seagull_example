package integration

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull-rpc/cluster"
	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

// BenchmarkChatSendParallel uses live SQLite and the selected transport. Every completed
// operation waits for every connected client's broadcast before reusing its
// slot. Eight slots are used by default. SEAGULL_BENCH_INFLIGHT permits
// a separate burst test without changing the subscription queue limits.
// SEAGULL_BENCH_RATE optionally schedules a target number of posts per
// second across all slots. A busy slot can delay a start, reported as lag.
// A run with N operations may use fewer than all senders when N < clients.
// Example: SEAGULL_BENCH_MAX_CLIENTS=500 SEAGULL_BENCH_MAX_NODES=8
// go test ./test/integration -run '^$' -bench '^BenchmarkChatSendParallel$' -benchtime=500x -benchmem
// The 500x choice gives every client an opportunity to send. Setup, seeding,
// joins and integrity checks are outside the timer. Broadcast frames are
// excluded from the hop count.
func BenchmarkChatSendParallel(b *testing.B) {
	benchmarkChatTopology(b, "")
}

// BenchmarkChatSendProcesses repeats the same workload with one real
// generated executable per worker. Each adds one scheduler slot. Go resource
// metrics cover the parent (clients and gateway), not the child processes.
func BenchmarkChatSendProcesses(b *testing.B) {
	binary := os.Getenv("SEAGULL_BENCH_NODE_BIN")
	if binary == "" {
		b.Skip("set SEAGULL_BENCH_NODE_BIN to the absolute path of seagull-node-chat")
	}
	root := os.Getenv("SEAGULL_BENCH_SIGNER_DIR")
	if root == "" {
		b.Fatal("set SEAGULL_BENCH_SIGNER_DIR to the isolated project used to build the node")
	}
	if !filepath.IsAbs(binary) || !filepath.IsAbs(root) {
		b.Fatal("benchmark project and node paths must be absolute")
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		b.Fatal(err)
	}
	binary, err = filepath.EvalSymlinks(binary)
	if err != nil {
		b.Fatal(err)
	}
	bin, err := filepath.EvalSymlinks(filepath.Join(root, "bin"))
	if err != nil {
		b.Fatal(err)
	}
	if filepath.Dir(binary) != bin {
		b.Fatal("node must be built in the isolated project's bin directory")
	}
	benchmarkChatTopology(b, binary)
}

func benchmarkChatTopology(b *testing.B, binary string) {
	quietBenchmark(b)
	maxClients := parallelBenchEnv("SEAGULL_BENCH_MAX_CLIENTS", 1, 1, 500)
	maxNodes := parallelBenchEnv("SEAGULL_BENCH_MAX_NODES", 1, 0, 8)
	for _, clientCount := range []int{1, 10, 50, 100, 500} {
		if clientCount > maxClients {
			continue
		}
		for _, nodes := range []int{0, 1, 2, 4, 8} {
			if nodes > maxNodes {
				continue
			}
			for _, key := range []string{"room", "user"} {
				b.Run(fmt.Sprintf("clients=%d/nodes=%d/key=%s", clientCount, nodes, key), func(b *testing.B) { runParallelChat(b, clientCount, nodes, key, binary) })
			}
		}
	}
}
func parallelBenchEnv(name string, fallback, lo, hi int) int {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < lo || n > hi {
		panic(fmt.Sprintf("invalid %s=%q (allowed %d..%d)", name, raw, lo, hi))
	}
	return n
}

type deliveryEntry struct {
	started   time.Time
	author    string
	seen      []bool
	remaining int
	done      chan struct{}
	allAt     time.Time
	err       error
	messageID int
	sender    int
	others    []int64 // one slot per recipient except the author
}
type deliveryMonitor struct {
	mu         sync.Mutex
	pending    map[string]*deliveryEntry
	unexpected uint64
}

func (m *deliveryMonitor) receive(index int, msg testkit.Event) {
	received := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	entry := m.pending[msg.OperationID]
	if entry == nil {
		m.unexpected++
		return
	}
	if entry.seen[index] {
		entry.err = fmt.Errorf("duplicate delivery to client %d", index)
		return
	}
	entry.seen[index] = true
	if index != entry.sender {
		slot := index
		if slot > entry.sender {
			slot--
		}
		entry.others[slot] = received.Sub(entry.started).Nanoseconds()
	}
	if entry.messageID == 0 {
		entry.messageID = msg.ID
	} else if entry.messageID != msg.ID {
		entry.err = fmt.Errorf("inconsistent event ID: %d vs %d", entry.messageID, msg.ID)
	}
	if msg.Author != entry.author || msg.Body != "parallel benchmark" || msg.ID < 1 {
		entry.err = fmt.Errorf("invalid event: %+v", msg)
	}
	entry.remaining--
	if entry.remaining == 0 {
		entry.allAt = time.Now()
		close(entry.done)
	}
}
func seedParallelUsers(b *testing.B, path string, n int) []string {
	b.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(b.Context(), nil)
	if err != nil {
		b.Fatal(err)
	}
	defer tx.Rollback()
	tickets := make([]string, n)
	expiry := time.Now().Add(time.Hour).Unix()
	for i := range n {
		name := fmt.Sprintf("bench%04d", i)
		ticket := fmt.Sprintf("bench-ticket-%032d", i)
		tickets[i] = ticket
		if _, err = tx.ExecContext(b.Context(), "INSERT INTO profiles (login_key,display_name,password_hash) VALUES (?,?,?)", name, name, []byte("unused-resume-only")); err != nil {
			b.Fatal(err)
		}
		if _, err = tx.ExecContext(b.Context(), "INSERT INTO logins (digest,login_key,expires_at) VALUES (?,?,?)", users.Digest(ticket), name, expiry); err != nil {
			b.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		b.Fatal(err)
	}
	return tickets
}

// Use the same capacity and identity issuer as the in-process fixture.
// Wait for authentication and registration before starting the timer.
func joinChatProcess(b testing.TB, d *demoCluster, binary, id string) {
	b.Helper()
	path := filepath.Join(d.dir, id+".json")
	if err := d.authority.Issue("chat", id, path); err != nil {
		b.Fatal(err)
	}
	cmd := exec.Command(binary, "-server", d.url, "-config", path, "-db", d.db, "-capacity", "1024", "-transport", d.nodeTransport())
	cmd.Dir = d.dir
	cmd.Env = append(os.Environ(), "GOMAXPROCS=1")
	var output bytes.Buffer
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		kill := time.AfterFunc(5*time.Second, func() { _ = cmd.Process.Kill() })
		defer kill.Stop()
		_ = cmd.Process.Signal(os.Interrupt)
		if err := cmd.Wait(); err != nil {
			b.Errorf("worker %s: %v: %s", id, err, output.String())
		}
	})
	d.wait(b, func(nodes map[string]cluster.Status) bool {
		_, connected := nodes[id]
		return connected
	})
}

func runParallelChat(b *testing.B, clientCount, nodes int, key, binary string) {
	d := benchCluster(b, false, key == "user")
	tickets := seedParallelUsers(b, d.db, clientCount)
	monitor := &deliveryMonitor{pending: make(map[string]*deliveryEntry)}
	clients := make([]*testkit.Client, clientCount)
	for i := range clientCount {
		idx := i
		c, err := d.connect(func(m testkit.Event) { monitor.receive(idx, m) })
		if err != nil {
			b.Fatal(err)
		}
		clients[i] = c
		b.Cleanup(c.Close)
		if _, err = c.Resume(tickets[i]); err != nil {
			b.Fatalf("resume %d: %v", i, err)
		}
		// Match a real room entry, outside the timer, on every transport.
		if err = c.Chat().History(&contracts.HistoryRequest{}, &contracts.History{}); err != nil {
			b.Fatal(err)
		}
	}
	for i := range nodes {
		id := fmt.Sprintf("bench-%d", i)
		if binary != "" {
			joinChatProcess(b, d, binary, id)
		} else {
			d.join(b, id, 1024, "chat")
		}
	}
	verify := d.stableLinks(b, nodes)
	before := d.calls().chat
	rate := parallelBenchEnv("SEAGULL_BENCH_RATE", 0, 0, 1_000_000)
	var lag, scheduled []int64
	if rate > 0 {
		lag = make([]int64, b.N)
		scheduled = make([]int64, b.N)
	}
	samples := make([]int64, b.N)
	deliveries := make([]int64, b.N)
	otherCount := clientCount - 1
	recipients := make([]int64, b.N*otherCount)
	var next atomic.Int64
	var failed atomic.Uint64
	var firstErr error
	var errMu sync.Mutex
	fail := func(err error) {
		failed.Add(1)
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
	}
	workers := min(parallelBenchEnv("SEAGULL_BENCH_INFLIGHT", 8, 1, 500), clientCount, b.N)
	var wg sync.WaitGroup
	b.ReportAllocs()
	b.ResetTimer()
	cpu0 := benchCPU()
	start := time.Now()
	for range workers {
		wg.Go(func() {
			for {
				if failed.Load() != 0 {
					return
				}
				index := int(next.Add(1) - 1)
				if index >= b.N {
					return
				}
				var due time.Time
				if rate > 0 {
					// Anchor every slot to the same clock so delays are visible
					// instead of shifting the entire schedule forward.
					due = start.Add(time.Second * time.Duration(index) / time.Duration(rate))
					time.Sleep(time.Until(due))
				}
				clientIndex := index % clientCount
				operation := fmt.Sprintf("parallel-%016d", index)
				entry := &deliveryEntry{
					started: time.Now(), author: fmt.Sprintf("bench%04d", clientIndex),
					seen: make([]bool, clientCount), remaining: clientCount, done: make(chan struct{}),
					sender: clientIndex, others: recipients[index*otherCount : (index+1)*otherCount],
				}
				if rate > 0 {
					lag[index] = entry.started.Sub(due).Nanoseconds()
				}
				monitor.mu.Lock()
				monitor.pending[operation] = entry
				monitor.mu.Unlock()
				ctx, cancel := context.WithTimeout(b.Context(), 30*time.Second)
				q := contracts.SendRequest{Operation: contracts.Operation{OperationID: operation}, Text: contracts.Text{Body: "parallel benchmark"}}
				var out contracts.Message
				err := clients[clientIndex].Chat().SendContext(ctx, &q, &out)
				samples[index] = time.Since(entry.started).Nanoseconds()
				if rate > 0 {
					scheduled[index] = lag[index] + samples[index]
				}
				if err == nil && (out.OperationID != operation || out.Author != entry.author || out.Body != q.Body || out.ID < 1) {
					err = fmt.Errorf("invalid acknowledgement %+v", out)
				}
				if err == nil {
					select {
					case <-entry.done:
					case <-ctx.Done():
						err = fmt.Errorf("delivery: %w", ctx.Err())
					}
				}
				cancel()
				monitor.mu.Lock()
				if err != nil && entry.remaining > 0 {
					for i, ok := range entry.seen {
						if !ok {
							err = fmt.Errorf("%w (missing %d recipients, first %d)", err, entry.remaining, i)
							break
						}
					}
				}
				if err == nil && entry.messageID != out.ID {
					err = fmt.Errorf("event ID %d differs from acknowledgement %d", entry.messageID, out.ID)
				}
				if entry.err != nil && err == nil {
					err = entry.err
				}
				if !entry.allAt.IsZero() {
					deliveries[index] = entry.allAt.Sub(entry.started).Nanoseconds()
				}
				delete(monitor.pending, operation)
				monitor.mu.Unlock()
				if err != nil {
					fail(fmt.Errorf("operation %d: %w", index, err))
				}
			}
		})
	}
	wg.Wait()
	elapsed := time.Since(start)
	cpu := benchCPU() - cpu0
	b.StopTimer()
	after := d.calls().chat
	remote := after - before
	monitor.mu.Lock()
	unexpected := monitor.unexpected
	monitor.mu.Unlock()
	if unexpected != 0 {
		fail(fmt.Errorf("unexpected or late events: %d", unexpected))
	}
	if failed.Load() != 0 {
		b.Fatalf("%d errors; first: %v", failed.Load(), firstErr)
	}
	verify()
	var wantRemote uint64
	if nodes > 0 {
		wantRemote = uint64(b.N)
	}
	if remote != wantRemote {
		b.Fatalf("remote reservations %d, want %d for %d requests", remote, wantRemote, b.N)
	}
	used := 0
	for _, node := range d.cfg.Gateway.Nodes() {
		if node.CallsByService["Chat"] != 0 {
			used++
		}
	}
	b.ReportMetric(float64(used), "nodes-used")
	db, err := sql.Open("sqlite", d.db)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	var count int
	if err = db.QueryRowContext(b.Context(), "SELECT COUNT(*) FROM room_messages").Scan(&count); err != nil || count != b.N {
		b.Fatalf("SQLite rows=%d want=%d: %v", count, b.N, err)
	}
	var integrity string
	if err = db.QueryRowContext(b.Context(), "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		b.Fatalf("integrity=%s: %v", integrity, err)
	}
	reportParallelPercentiles(b, samples, "rpc")
	if rate > 0 {
		b.ReportMetric(float64(rate), "target-RPC/s")
		reportParallelPercentiles(b, lag, "lag")
		reportParallelPercentiles(b, scheduled, "scheduled")
	}
	reportParallelPercentiles(b, deliveries, "delivery")
	if len(recipients) > 0 {
		reportParallelPercentiles(b, recipients, "recipient")
		if recipients[0] <= 0 {
			b.Fatal("missing non-author delivery sample")
		}
	}
	b.ReportMetric(float64(otherCount), "recipients/op")
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	b.ReportMetric(float64(b.N)/elapsed.Seconds(), "RPC/s")
	b.ReportMetric(float64(b.N*clientCount)/elapsed.Seconds(), "deliveries/s")
	b.ReportMetric(float64(remote)/float64(b.N), "remote/op")
	b.ReportMetric(2+2*float64(remote)/float64(b.N), "rpc-hops/op")
	b.ReportMetric(float64(clientCount), "deliveries/op")
	b.ReportMetric(float64(workers), "inflight-max")
	b.ReportMetric(0, "errors")
	b.ReportMetric(float64(mem.HeapAlloc), "heap-B")
	b.ReportMetric(float64(runtime.NumGoroutine()), "goroutines")
	if cpu0 >= 0 && cpu >= 0 {
		b.ReportMetric(float64(cpu)/float64(b.N), "cpu-ns/op")
	}
}
func reportParallelPercentiles(b *testing.B, values []int64, label string) {
	slices.Sort(values)
	for _, p := range []int{50, 95, 99} {
		b.ReportMetric(float64(values[(len(values)*p+99)/100-1]), fmt.Sprintf("%s-p%d-ns", label, p))
	}
	b.ReportMetric(float64(values[len(values)-1]), label+"-max-ns")
}
