package integration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull-rpc/cluster"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/internal/storages/db_sql"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

// SEAGULL_STRESS=5m SEAGULL_SEED=123 go test ./test/integration -run '^TestClusterStress$' -count=1
func TestClusterStress(t *testing.T) {
	raw := os.Getenv("SEAGULL_STRESS")
	if raw == "" {
		t.Skip("set SEAGULL_STRESS to a duration")
	}
	duration, err := time.ParseDuration(raw)
	if err != nil || duration <= 0 {
		t.Fatalf("invalid SEAGULL_STRESS %q", raw)
	}
	seed := time.Now().UnixNano()
	if s := os.Getenv("SEAGULL_SEED"); s != "" {
		seed, err = strconv.ParseInt(s, 10, 64)
		if err != nil {
			t.Fatalf("invalid SEAGULL_SEED %q: %v", s, err)
		}
	}
	t.Logf("stress duration=%s seed=%d", duration, seed)
	verifyClusterCleanup(t)
	d := newDemoCluster(t, false)
	// The four publishers occasionally log out. This extra subscriber stays
	// logged in throughout and must see every committed ID in order.
	var auditMu sync.Mutex
	var audit []contracts.Message
	videoClient := d.dial(t, "stressvideo", func(msg testkit.Event) {
		auditMu.Lock()
		audit = append(audit, msg.Message)
		auditMu.Unlock()
	})
	const clients = 4
	var mu sync.Mutex
	received := make([][]contracts.Message, clients)
	cs := make([]*testkit.Client, clients)
	for i := range cs {
		i := i
		c, err := dialWS(d.url, func(m testkit.Event) { mu.Lock(); received[i] = append(received[i], m.Message); mu.Unlock() })
		if err != nil {
			t.Fatal(err)
		}
		cs[i] = c
		defer c.Close()
		if _, err := c.Enter(fmt.Sprintf("stress%d", i), "stress-password", true); err != nil {
			t.Fatal(err)
		}
	}
	abort, stopOnFailure := context.WithCancel(t.Context())
	defer stopOnFailure()
	ctx, cancel := context.WithTimeout(abort, duration)
	defer cancel()
	start := make(chan struct{})
	failures := make(chan error, clients+1)
	var failOnce sync.Once
	report := func(err error) { failOnce.Do(func() { failures <- err; stopOnFailure() }) }
	var retryCount atomic.Uint64
	var nodeEpoch atomic.Uint64
	nodeLost := func(err error, before uint64) bool {
		if err == nil {
			return false
		}
		var failure *rpc.Error
		transportLoss := errors.As(err, &failure) && failure.Code == cluster.UnknownOutcome
		after := nodeEpoch.Load()
		return transportLoss && (before != after || after%2 == 1)
	}
	// Retry only a lost RPC channel. Other errors remain visible and fatal.
	retry := func(label string, attempt func(context.Context) error) error {
		deadline, done := context.WithTimeout(abort, 5*time.Second)
		defer done()
		for {
			before := nodeEpoch.Load()
			err := attempt(deadline)
			if err == nil {
				return nil
			}
			if !nodeLost(err, before) {
				return fmt.Errorf("%s: %w", label, err)
			}
			t.Logf("retry %s after node disconnect: %v", label, err)
			retryCount.Add(1)
			timer := time.NewTimer(10 * time.Millisecond)
			select {
			case <-deadline.Done():
				timer.Stop()
				return fmt.Errorf("%s: retries exhausted after channel loss: %w", label, err)
			case <-timer.C:
			}
		}
	}
	var wg sync.WaitGroup
	var acknowledged []contracts.Message
	var uncertain uint64
	routed := map[string]map[string]uint64{}
	for i, c := range cs {
		wg.Add(1)
		go func(i int, c *testkit.Client) {
			defer wg.Done()
			<-start
			rng := rand.New(rand.NewSource(seed + int64(i)*100003))
			ticker := time.NewTicker(50 * time.Millisecond)
			defer ticker.Stop()
			for n := 0; ; n++ {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
				operationID := fmt.Sprintf("%d-%d-%d", seed, i, n)
				body := fmt.Sprintf("body %d/%d/%d", seed, i, n)
				var msg contracts.Message
				send := func(parent context.Context, timeout time.Duration) error {
					call, done := context.WithTimeout(parent, timeout)
					defer done()
					// Each attempt owns its request and response, even after a timeout.
					req := contracts.SendRequest{Operation: contracts.Operation{OperationID: operationID}, Text: contracts.Text{Body: body}}
					var out contracts.Message
					if err := c.Chat().SendContext(call, &req, &out); err != nil {
						return err
					}
					msg = out
					return nil
				}
				timeout := 5 * time.Second
				if rng.Intn(4) == 0 {
					timeout = time.Millisecond
				}
				before := nodeEpoch.Load()
				err := send(abort, timeout)
				if errors.Is(err, context.DeadlineExceeded) && timeout == time.Millisecond {
					mu.Lock()
					uncertain++
					mu.Unlock()
					err = retry("send after timeout", func(ctx context.Context) error { return send(ctx, 5*time.Second) })
				} else if nodeLost(err, before) {
					t.Logf("retry send %s after node disconnect: %v", operationID, err)
					retryCount.Add(1)
					err = retry("send after channel loss", func(ctx context.Context) error { return send(ctx, 5*time.Second) })
				}
				if err != nil {
					report(fmt.Errorf("client %d send %s: %w", i, operationID, err))
					return
				}
				if msg.Author != fmt.Sprintf("stress%d", i) || msg.Body != body || msg.OperationID != operationID {
					report(fmt.Errorf("bad acknowledgement: %+v", msg))
					return
				}
				if rng.Intn(8) == 0 {
					original := msg
					err := retry("repeat send", func(ctx context.Context) error { return send(ctx, 5*time.Second) })
					if err != nil || msg != original {
						report(fmt.Errorf("repeated operation %s: got %+v, want %+v: %v", operationID, msg, original, err))
						return
					}
				}
				mu.Lock()
				acknowledged = append(acknowledged, msg)
				mu.Unlock()
				if rng.Intn(6) == 0 {
					var h contracts.History
					err = retry("history", func(ctx context.Context) error {
						var out contracts.History
						err := c.Chat().HistoryContext(ctx, &contracts.HistoryRequest{}, &out)
						if err == nil {
							h = out
						}
						return err
					})
					if err != nil {
						report(err)
						return
					}
					for j := 1; j < len(h.Messages); j++ {
						if h.Messages[j-1].ID >= h.Messages[j].ID {
							report(fmt.Errorf("history order: %+v", h.Messages))
							return
						}
					}
				}
				if rng.Intn(12) == 0 {
					err := retry("save bookmark", func(ctx context.Context) error {
						return c.Bookmarks().SaveContext(ctx, &contracts.BookmarksSaveRequest{MessageID: msg.ID}, &contracts.BookmarksSaveResponse{})
					})
					if err != nil {
						report(err)
						return
					}
					var items contracts.BookmarksListResponse
					err = retry("list bookmarks", func(ctx context.Context) error {
						var out contracts.BookmarksListResponse
						err := c.Bookmarks().ListContext(ctx, &contracts.BookmarksListRequest{}, &out)
						if err == nil {
							items = out
						}
						return err
					})
					if err != nil {
						report(err)
						return
					}
					found := false
					for _, b := range items.Items {
						if b.Author == msg.Author && b.Body == msg.Body {
							found = true
							err := retry("remove bookmark", func(ctx context.Context) error {
								return c.Bookmarks().RemoveContext(ctx, &contracts.BookmarksRemoveRequest{BookmarkID: b.ID}, &contracts.BookmarksRemoveResponse{})
							})
							if err != nil {
								report(err)
								return
							}
							break
						}
					}
					if !found {
						report(fmt.Errorf("saved message missing: %+v", msg))
						return
					}
				}
				if rng.Intn(15) == 0 {
					err := retry("export", func(parent context.Context) error {
						call, done := context.WithTimeout(parent, 5*time.Second)
						defer done()
						stream, err := c.Conn.OpenStream(call, "VirtualChat.Export", struct{}{})
						if err != nil {
							return fmt.Errorf("open (%T): %w", err, err)
						}
						defer stream.Close()
						if err = stream.CloseWrite(); err != nil {
							return fmt.Errorf("finish upload (%T): %w", err, err)
						}
						if _, err = io.Copy(io.Discard, stream); err != nil {
							return fmt.Errorf("read (%T): %w", err, err)
						}
						var out contracts.ChatExportResponse
						if err = stream.Result(&out); err != nil {
							return fmt.Errorf("result (%T): %w", err, err)
						}
						return nil
					})
					if err != nil {
						report(err)
						return
					}
				}
				if rng.Intn(25) == 0 {
					call, done := context.WithTimeout(abort, 5*time.Second)
					err := c.Accounts().LogoutContext(call, &contracts.LogoutRequest{}, &contracts.Empty{})
					done()
					if err != nil {
						report(fmt.Errorf("logout: %w", err))
						return
					}
					call, done = context.WithTimeout(abort, 5*time.Second)
					var profile contracts.Profile
					err = c.Accounts().LoginContext(call, &contracts.LoginRequest{Credentials: contracts.Credentials{Login: fmt.Sprintf("stress%d", i), Password: "stress-password"}}, &profile)
					done()
					if err != nil {
						report(fmt.Errorf("login: %w", err))
						return
					}
					if profile.Name != fmt.Sprintf("stress%d", i) {
						report(fmt.Errorf("login profile: %+v", profile))
						return
					}
					err = retry("history after login", func(ctx context.Context) error {
						return c.Chat().HistoryContext(ctx, &contracts.HistoryRequest{}, &contracts.History{})
					})
					if err != nil {
						report(err)
						return
					}
				}
			}
		}(i, c)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		rng := rand.New(rand.NewSource(seed + 987654))
		cycle := 0
		previousCapacity := map[string]int{}
		ticker := time.NewTicker(350 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			id := []string{"chat", "video", "both"}[cycle%3]
			cycle++
			profile := map[string]string{"chat": "chat", "video": "video", "both": "chat-video"}[id]
			capacity := 2 + rng.Intn(7)
			if capacity == previousCapacity[id] {
				capacity = 2 + (capacity-1)%7
			}
			previousCapacity[id] = capacity
			connect, done := context.WithTimeout(abort, 5*time.Second)
			worker, err := d.worker(connect, id, profile, capacity)
			if err != nil {
				done()
				report(fmt.Errorf("connect worker: %w", err))
				return
			}
			status, ok := d.cfg.Gateway.Nodes()[id]
			if !ok || status.Capacity != capacity {
				worker.Close()
				done()
				report(fmt.Errorf("worker %s capacity: got %+v, want %d", id, status, capacity))
				return
			}
			if profile == "video" || profile == "chat-video" {
				call, cancelVideo := context.WithTimeout(abort, 5*time.Second)
				stream, videoErr := videoClient.Conn.OpenStream(call, "Video.Play", contracts.PlayRequest{})
				if videoErr == nil {
					videoErr = stream.CloseWrite()
					if videoErr == nil {
						var header [16]byte
						_, videoErr = io.ReadFull(stream, header[:])
						if videoErr == nil && string(header[4:8]) != "ftyp" {
							videoErr = fmt.Errorf("invalid video header: %q", header[4:8])
						}
					}
					stream.Close() // Cancel early; the demo video lasts eight seconds.
				}
				cancelVideo()
				if videoErr != nil {
					worker.Close()
					done()
					report(fmt.Errorf("video on %s: %w", id, videoErr))
					return
				}
			}
			select {
			case <-ctx.Done():
				nodeEpoch.Add(1)
				worker.Close()
				nodeEpoch.Add(1)
				done()
				return
			case <-ticker.C:
				mu.Lock()
				status := d.cfg.Gateway.Nodes()[id]
				if routed[id] == nil {
					routed[id] = map[string]uint64{}
				}
				for name, count := range status.CallsByService {
					routed[id][name] += count
				}
				mu.Unlock()
				nodeEpoch.Add(1)
				worker.Close()
				done()
			}
			deadline := time.NewTimer(5 * time.Second)
			poll := time.NewTicker(5 * time.Millisecond)
			for len(d.cfg.Gateway.Nodes()) != 0 {
				select {
				case <-deadline.C:
					poll.Stop()
					report(fmt.Errorf("worker %s did not disconnect", id))
					return
				case <-abort.Done():
					deadline.Stop()
					poll.Stop()
					return
				case <-poll.C:
				}
			}
			deadline.Stop()
			poll.Stop()
			nodeEpoch.Add(1)
		}
	}()
	close(start)
	wg.Wait()
	// Use a fresh node connection after all workers have closed.
	checkCtx, checkCancel := context.WithTimeout(t.Context(), 10*time.Second)
	checkDB, checkErr := dbsql.OpenNode(checkCtx, d.db)
	if checkErr == nil {
		checkErr = errors.Join(checkDB.IntegrityCheck(checkCtx), checkDB.Close())
	}
	checkCancel()
	if checkErr != nil {
		t.Errorf("SQLite integrity check: %v", checkErr)
	}
	close(failures)
	for err := range failures {
		t.Error(err)
	}
	if t.Failed() {
		return
	}
	if duration >= 10*time.Second {
		for id, services := range map[string][]string{"chat": {"Chat"}, "video": {"Video"}, "both": {"Chat", "Video"}} {
			for _, name := range services {
				if routed[id][name] == 0 {
					t.Errorf("no %s reservations on %s: %v", name, id, routed)
				}
			}
		}
		if t.Failed() {
			return
		}
	}
	sort.Slice(acknowledged, func(i, j int) bool { return acknowledged[i].ID < acknowledged[j].ID })
	for i, m := range acknowledged {
		if m.ID != i+1 {
			t.Fatalf("duplicate or missing ID at %d: %+v", i, m)
		}
	}
	var history contracts.History
	if err := cs[0].Chat().History(&contracts.HistoryRequest{}, &history); err != nil {
		t.Fatal(err)
	}
	first := len(acknowledged) - 100
	if first < 0 {
		first = 0
	}
	expected := acknowledged[first:]
	if len(history.Messages) != len(expected) {
		t.Fatalf("history length=%d want=%d", len(history.Messages), len(expected))
	}
	for i := range expected {
		if history.Messages[i] != expected[i] {
			t.Fatalf("history[%d]=%+v want %+v", i, history.Messages[i], expected[i])
		}
	}
	drainUntil := time.Now().Add(5 * time.Second)
	for {
		auditMu.Lock()
		if len(audit) >= len(acknowledged) || time.Now().After(drainUntil) {
			break
		}
		auditMu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	if len(audit) != len(acknowledged) {
		t.Errorf("uninterrupted subscriber received %d events for %d commits", len(audit), len(acknowledged))
	}
	for n := 0; n < min(len(audit), len(acknowledged)); n++ {
		if audit[n] != acknowledged[n] {
			t.Errorf("broadcast %d differs from committed receipt", n)
			break
		}
	}
	t.Logf("uninterrupted subscriber received %d events, integrity_check=ok", len(audit))
	auditMu.Unlock()
	mu.Lock()
	defer mu.Unlock()
	for i, messages := range received {
		last := 0
		for _, m := range messages {
			if m.ID <= last || m.ID > len(acknowledged) || m != acknowledged[m.ID-1] {
				t.Fatalf("client %d invalid or out-of-order broadcast: %+v", i, m)
			}
			last = m.ID
		}
		if duration >= 10*time.Second && last == 0 {
			t.Errorf("client %d received no broadcasts", i)
		}
	}
	t.Logf("acknowledged %d operations; timeout retries=%d; channel retries=%d; worker reservations=%v", len(acknowledged), uncertain, retryCount.Load(), routed)
}
