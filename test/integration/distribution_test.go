package integration

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/v-grabko1999/seagull-rpc"
	rpcclient "github.com/v-grabko1999/seagull-rpc/client"
	"github.com/v-grabko1999/seagull-rpc/cluster"
	"github.com/v-grabko1999/seagull-rpc/cluster/nodehost"
	nodeseagull "github.com/v-grabko1999/seagull-rpc/cluster/nodehost/seagull"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	rpcserver "github.com/v-grabko1999/seagull-rpc/server"
	"github.com/v-grabko1999/seagull_example/contracts"
	api "github.com/v-grabko1999/seagull_example/internal/generated/server"
	"github.com/v-grabko1999/seagull_example/internal/modules/room"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/internal/service"
	"github.com/v-grabko1999/seagull_example/internal/storages/db_sql"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

type demoCluster struct {
	url, db, dir string
	publicKey    ed25519.PublicKey
	cfg          *api.Application
	authority    *nodeseagull.Authority
	mu           sync.Mutex
	bench        *benchLinks
	creds        map[string]nodehost.Credential
}

func TestMissingChatImplementation(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("missing service was accepted at startup")
		}
	}()
	api.BindChat(nil)
}

// Non-parallel tests only. Snapshot before setup and verify last, after every
// client, node, stream, listener and database cleanup registered by the test.
func verifyClusterCleanup(t *testing.T) {
	t.Helper()
	baseline := goleak.IgnoreCurrent()
	t.Cleanup(func() { goleak.VerifyNone(t, baseline) })
}

func TestClusterCleanup(t *testing.T) {
	verifyClusterCleanup(t)
	d := newDemoCluster(t, false)
	member := d.dial(t, "Marta", nil)
	for round := range 3 {
		n := d.join(t, "both", 1, "chat-video")
		if _, err := member.Post(fmt.Sprintf("round %d", round)); err != nil {
			t.Fatal(err)
		}
		for i := range 4 {
			s, err := member.Conn.OpenStream(t.Context(), "Chat.Export", struct{}{})
			if err != nil {
				t.Fatal(err)
			}
			if i%2 == 0 {
				var out contracts.ChatExportResponse
				err = s.Result(&out)
				if err != nil || out.Count != round+1 {
					t.Fatal(out.Count, err)
				}
			}
			s.Close()
			d.wait(t, func(m map[string]cluster.Status) bool {
				return len(m) == 1 && m["both"].Busy == 0
			})
		}
		// Lose the node while its last relay is waiting for an upload FIN.
		s, err := member.Conn.OpenStream(t.Context(), "Chat.Export", struct{}{})
		if err != nil {
			t.Fatal(err)
		}
		n.Close()
		d.wait(t, func(m map[string]cluster.Status) bool { return len(m) == 0 })
		s.Close()
	}
}

func newDemoCluster(t testing.TB, mono bool) *demoCluster {
	t.Helper()
	return startCluster(t, server.Options{Local: mono})
}
func hasDemoProfiles() bool {
	builders := api.NodeBuilders()
	return builders["chat"] != nil && builders["video"] != nil && builders["chat-video"] != nil
}
func startCluster(t testing.TB, opts server.Options) *demoCluster {
	t.Helper()
	return startClusterContext(t, t.Context(), opts)
}
func startClusterContext(t testing.TB, ctx context.Context, opts server.Options) *demoCluster {
	t.Helper()
	if !opts.Local && !hasDemoProfiles() {
		t.Skip("integration scenario requires the example's chat, video and chat-video profiles")
	}
	dir := t.TempDir()
	opts.Dir = filepath.Join(dir, "authority")
	d := &demoCluster{dir: dir, db: filepath.Join(dir, "profiles.db"), creds: map[string]nodehost.Credential{}}
	if opts.Signer != nil {
		d.publicKey = append(ed25519.PublicKey(nil), opts.Signer.Key.Public().(ed25519.PublicKey)...)
	}
	// Chrome requires an actual loopback document for local network access.
	// Keep all other paths, including /identity on a pinned server, untouched.
	pages := http.NewServeMux()
	pages.HandleFunc("GET /bench.html", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!doctype html><title>Chat benchmark</title>"))
	})
	handler, app, stop, err := server.Start(ctx, pages, d.db, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := stop(); err != nil {
			t.Error(err)
		}
	})
	d.cfg = app
	if !opts.Local {
		d.authority, err = nodeseagull.OpenWithSigner(opts.Dir, api.NodeProfiles(), opts.Signer)
		if err != nil {
			t.Fatal(err)
		}
	}
	host := httptest.NewServer(handler)
	t.Cleanup(host.Close)
	d.url = host.URL
	return d
}
func (d *demoCluster) dial(t testing.TB, name string, receive func(testkit.Event)) *testkit.Client {
	t.Helper()
	c, err := d.connect(receive)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	if name != "" {
		if _, err := c.Enter(name, "test-only-password", true); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func (d *demoCluster) credential(id, profile string) (nodehost.Credential, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c, ok := d.creds[id]; ok {
		if c.Profile != profile {
			return nodehost.Credential{}, fmt.Errorf("identity %s already bound to %s", id, c.Profile)
		}
		return c, nil
	}
	path := filepath.Join(d.dir, id+".json")
	if err := d.authority.Issue(profile, id, path); err != nil {
		return nodehost.Credential{}, err
	}
	c, err := nodehost.Read(path)
	if err == nil {
		d.creds[id] = c
	}
	return c, err
}
func (d *demoCluster) attach(ctx context.Context, id, profile string, w *cluster.Worker) (*rpcclient.Client, error) {
	c, err := d.credential(id, profile)
	if err != nil {
		return nil, err
	}
	cfg, p, err := nodeseagull.SettingsFor(d.url, c, d.nodeTransport())
	if err != nil {
		return nil, err
	}
	return w.Connect(ctx, cfg, p())
}

type testWorker struct {
	*rpcclient.Client
	stop func() error
}

func (w *testWorker) Close() error { return w.stop() }

func (d *demoCluster) worker(ctx context.Context, id, profile string, capacity int) (*testWorker, error) {
	build := api.NodeBuilders()[profile]
	if build == nil {
		return nil, fmt.Errorf("unknown profile %q", profile)
	}
	services, release, err := build(ctx, service.WithDatabase(profile, d.db))
	if err != nil {
		return nil, err
	}
	c, err := d.attach(ctx, id, profile, cluster.NewWorker(api.ApplicationVersion, capacity, services...))
	if err != nil {
		return nil, errors.Join(err, release())
	}
	return &testWorker{c, sync.OnceValue(func() error { return errors.Join(c.Close(), release()) })}, nil
}
func (d *demoCluster) join(t testing.TB, id string, capacity int, profile string) *testWorker {
	t.Helper()
	c, err := d.worker(t.Context(), id, profile, capacity)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
	return c
}

func (d *demoCluster) wait(t testing.TB, ready func(map[string]cluster.Status) bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	for !ready(d.cfg.Gateway.Nodes()) {
		select {
		case <-ctx.Done():
			t.Fatalf("cluster did not converge: %+v", d.cfg.Gateway.Nodes())
		case <-tick.C:
		}
	}
}

type executions struct{ video, chat uint64 }

func (d *demoCluster) calls() (e executions) {
	if d.cfg.Gateway != nil {
		for _, s := range d.cfg.Gateway.Nodes() {
			e.video += s.CallsByService["Video"]
			e.chat += s.CallsByService["Chat"]
		}
	}
	return
}
func (d *demoCluster) expect(t testing.TB, start executions, video, chat uint64) {
	t.Helper()
	want := executions{start.video + video, start.chat + chat}
	if got := d.calls(); got != want {
		t.Fatalf("worker reservations %+v, want %+v", got, want)
	}
}
func sendDTO(id string) contracts.SendRequest {
	return contracts.SendRequest{Operation: contracts.Operation{OperationID: id}, Text: contracts.Text{Body: "  one entry  "}}
}

// All topology changes happen on a live client, without reconnecting or
// creating another authoritative room. Capacity 1 is shared by both services.
func TestIndependentPlacement(t *testing.T) {
	d := newDemoCluster(t, false)
	c := d.dial(t, "Kira", nil)
	send := func(i int, video, chat uint64) {
		t.Helper()
		before := d.calls()
		q := sendDTO(fmt.Sprintf("id%d", i))
		var out contracts.Message
		if err := c.Chat().Send(&q, &out); err != nil || out.Author != "Kira" || out.Body != "one entry" || out.ID != i {
			t.Fatal(i, out, err)
		}
		d.expect(t, before, video, chat)
		var history contracts.History
		if err := c.Conn.Call(t.Context(), "VirtualChat.History", struct{}{}, &history); err != nil || len(history.Messages) != i || history.Messages[i-1] != out {
			t.Fatal(history, err)
		}
		d.expect(t, before, video, chat*2)
	}
	send(1, 0, 0)
	a := d.join(t, "a", 1, "video")
	send(2, 0, 0)
	chat := d.join(t, "c", 1, "chat")
	send(3, 0, 1)
	a.Close()
	d.wait(t, func(s map[string]cluster.Status) bool { return len(s) == 1 })
	send(4, 0, 1)
	chat.Close()
	d.wait(t, func(s map[string]cluster.Status) bool { return len(s) == 0 })
	both := d.join(t, "both", 1, "chat-video")
	send(5, 0, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	stream, err := c.Conn.OpenStream(ctx, "Chat.Export", struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if d.cfg.Gateway.Nodes()["both"].Busy != 1 {
		t.Fatal("expected a reserved stream")
	}
	send(6, 0, 0)
	if err := stream.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, stream); err != nil {
		t.Fatal(err)
	}
	var result contracts.ChatExportResponse
	if err := stream.Result(&result); err != nil || result.Count != 6 {
		t.Fatal(err, result)
	}
	d.wait(t, func(s map[string]cluster.Status) bool { return s["both"].Busy == 0 })
	both.Close()
	d.wait(t, func(s map[string]cluster.Status) bool { return len(s) == 0 })
	send(7, 0, 0)
	d.join(t, "both", 3, "chat-video")
	if d.cfg.Gateway.Nodes()["both"].Capacity != 3 {
		t.Fatal("changed capacity ignored")
	}
	send(8, 0, 1)
}

func TestAdmissionAllEntrypoints(t *testing.T) {
	d := newDemoCluster(t, false)
	d.join(t, "both", 4, "chat-video")
	guest := d.dial(t, "", nil)
	denied := func(c *testkit.Client) {
		t.Helper()
		start := d.calls()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		for _, name := range []string{"Chat.History", "VirtualChat.History", "Chat.Peers", "Chat.Send", "VirtualChat.Send", "Auth.Check", "Dependency.Auth.Check", "Dependency.ChatData.History", "Node.Join"} {
			var out struct{}
			if err := c.Conn.Call(ctx, name, sendDTO("not-sent"), &out); err == nil || ctx.Err() != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		for _, name := range []string{"Chat.Export", "VirtualChat.Export", "Video.Play"} {
			if s, err := c.Conn.OpenStream(ctx, name, struct{}{}); err == nil {
				s.Close()
				t.Fatalf("guest stream %s admitted", name)
			}
		}
		calls := []rpc.BatchCall{{Method: "Chat.History", Args: struct{}{}}, {Method: "VirtualChat.History", Args: struct{}{}}, {Method: "Chat.Send", Args: sendDTO("denied-batch")}}
		failures, err := c.Conn.CallBatch(ctx, calls)
		if err != nil || len(failures) != len(calls) {
			t.Fatal(err, failures)
		}
		for i, err := range failures {
			if err == nil {
				t.Fatalf("batch item %d passed", i)
			}
		}
		d.expect(t, start, 0, 0)
	}
	denied(guest)
	state, err := guest.Enter("Myron", "test-only-password", true)
	if err != nil {
		t.Fatal(err)
	}
	start := d.calls()
	errorsByCall, err := guest.Conn.CallBatch(t.Context(), []rpc.BatchCall{{Method: "Chat.History", Args: struct{}{}}, {Method: "VirtualChat.Send", Args: sendDTO("batch")}})
	if err != nil || len(errorsByCall) != 2 || errorsByCall[0] != nil || errorsByCall[1] != nil {
		t.Fatal(err, errorsByCall)
	}
	d.expect(t, start, 0, 2)
	resumed := d.dial(t, "", nil)
	if _, err := resumed.Resume(state.Ticket); err != nil {
		t.Fatal(err)
	}
	if err := guest.Logout(true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-resumed.Conn.Session().Done():
	case <-time.After(5 * time.Second):
		t.Fatal("revoked session still open")
	}
	denied(guest)
	if _, err := guest.Resume(state.Ticket); err == nil {
		t.Fatal("revoked ticket accepted")
	}
	// Simulate a ticket that expired between closing the app and resuming.
	state, err = guest.Enter("Myron", "test-only-password", false)
	if err != nil {
		t.Fatal(err)
	}
	guest.Close()
	// Closing the peer concurrently releases its active grant. Allow that
	// writer to finish before forcing the durable login to expire.
	db, err := sql.Open("sqlite", d.db+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	changed, err := db.ExecContext(t.Context(), "UPDATE logins SET expires_at=0 WHERE digest=?", users.Digest(state.Ticket))
	if err != nil {
		t.Fatal(err)
	}
	if rows, _ := changed.RowsAffected(); rows != 1 {
		t.Fatalf("expiry fixture updated %d rows", rows)
	}
	expired := d.dial(t, "", nil)
	if _, err := expired.Resume(state.Ticket); err == nil {
		t.Fatal("expired ticket accepted")
	}
	denied(expired)
}

type checkPost func(rpc.Request) (service.Actor, error)

func (f checkPost) Check(r rpc.Request) (service.Actor, error) { return f(r) }

// Use production bindings and SQLite with a fault injected inside the local
// tree, without reintroducing an RPC service for its authorization policy.
func (d *demoCluster) customChat(t *testing.T, decorate func(service.Auth) service.Auth, after func()) *rpcclient.Client {
	t.Helper()
	db, err := dbsql.OpenNode(t.Context(), d.db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	u := users.New(db)
	var policy service.Auth = service.NewAuth(u)
	if decorate != nil {
		policy = decorate(policy)
	}
	svc := api.BindChat(service.NewChat(room.New(db), policy, u,
		seagull.ServiceTelemetry(t.Context(), "Chat"), seagull.ServiceLogger(t.Context(), "Chat")))
	worker := cluster.NewWorker(api.ApplicationVersion, 1, rpc.ServiceFunc(func(reg *rpc.Registry) {
		svc.RegisterRPC(reg)
		if after != nil {
			reg.AfterSuccess("Chat.Send", after)
		}
	}))
	c, err := d.attach(t.Context(), "c", "chat", worker)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

type admissionFailure struct{ cause error }

func (a admissionFailure) Authorized(rpc.Request) (bool, error) {
	return false, a.cause
}

func TestAuthFailureIsNotHiddenByValidation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		code  int
	}{
		{"denied", nil, rpc.Unauthenticated},
		{"denied invalid input", nil, rpc.InvalidArgument},
		{"unavailable", &rpc.Error{Code: 503, Msg: "policy backend unavailable"}, 503},
		{"deadline", context.DeadlineExceeded, rpc.DeadlineExceeded},
		{"canceled", context.Canceled, rpc.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, provider := policyListener(t, func(*rpcserver.Server) *rpc.Registry {
				reg := rpc.NewRegistry()
				api.BindChat(&service.Chat{}).RegisterRPC(reg)
				return reg
			}, admissionFailure{cause: tc.cause})
			c, err := rpcclient.New(provider())
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if err = c.Start(t.Context(), cfg); err != nil {
				t.Fatal(err)
			}
			// Invalid input takes precedence over a regular access denial.
			// Infrastructure and cancellation failures must survive validation
			// and the wire even if the caller is still live.
			var input contracts.SendRequest
			if tc.code == rpc.Unauthenticated {
				input.OperationID, input.Body = "denied", "valid body"
			}
			err = c.Call(t.Context(), "Chat.Send", input, &contracts.Message{})
			var failure *rpc.Error
			if !errors.As(err, &failure) || failure.Code != tc.code {
				t.Fatalf("Chat.Send admission failure masked: %v, expected %d", err, tc.code)
			}
			if (tc.cause == context.DeadlineExceeded || tc.cause == context.Canceled) && !errors.Is(err, tc.cause) {
				t.Fatalf("lost cancellation semantics: %v", err)
			}
		})
	}
}

func TestAuthRefusalAndRevocation(t *testing.T) {
	d := newDemoCluster(t, false)
	c := d.dial(t, "Lesya", nil)
	w := d.customChat(t, func(service.Auth) service.Auth {
		return checkPost(func(r rpc.Request) (service.Actor, error) {
			if r.Session.Get("user") != "Lesya" || r.Session.Get("membership") == "" || r.Session.Get("ticket") != "" || r.Session.ID() == r.Endpoint.State().ID() {
				return service.Actor{}, errors.New("unexpected session projection")
			}
			return service.Actor{}, &rpc.Error{Code: 403, Msg: "posting denied"}
		})
	}, nil)
	var rpcErr *rpc.Error
	if _, err := c.Post("denied"); !errors.As(err, &rpcErr) || rpcErr.Code != 403 {
		t.Fatal(err)
	}
	d.expect(t, executions{}, 0, 1)
	w.Close()
	d.wait(t, func(n map[string]cluster.Status) bool { return len(n) == 0 })
	gate := make(chan struct{})
	entered := make(chan struct{})
	d.customChat(t, func(next service.Auth) service.Auth {
		return checkPost(func(r rpc.Request) (service.Actor, error) {
			if r.Session.Get("user") == "Lesya" {
				close(entered)
				select {
				case <-gate:
				case <-r.Done():
					return service.Actor{}, r.Err()
				}
			}
			return next.Check(r)
		})
	}, nil)
	result := make(chan error, 1)
	oldSession := c.Conn.Session()
	go func() { _, err := c.Post("too late"); result <- err }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no local policy check")
	}
	if err := c.Logout(false); err != nil {
		t.Fatal(err)
	}
	if c.Conn.Session().ID() == oldSession.ID() || oldSession.Context().Err() == nil {
		t.Fatal("logout reused the old session")
	}
	if _, err := c.Enter("Other", "test-only-password", true); err != nil {
		t.Fatal(err)
	}
	before := d.calls()
	close(gate)
	select {
	case err := <-result:
		// A revoked grant can be rejected by the worker or interrupted
		// by the gateway closing the original session after logout.
		if !errors.Is(err, context.Canceled) && !errors.Is(err, rpc.ErrEndpointClosed) && (!errors.As(err, &rpcErr) || rpcErr.Code != 403) {
			t.Fatal("unexpected result for a revoked grant", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("delayed check did not finish")
	}
	d.expect(t, before, 0, 0)
	var h contracts.History
	if err := c.Chat().History(&contracts.HistoryRequest{}, &h); err != nil || len(h.Messages) != 0 {
		t.Fatal(h, err)
	}
}

func TestLostReplyRequiresExplicitRetry(t *testing.T) {
	d := newDemoCluster(t, false)
	c := d.dial(t, "Olesya", nil)
	observer := make(chan testkit.Event, 4)
	d.dial(t, "Witness", func(m testkit.Event) { observer <- m })
	committedOnNode := make(chan struct{})
	release := make(chan struct{})
	w := d.customChat(t, nil, func() { close(committedOnNode); <-release })
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	done := make(chan error, 1)
	go func() { _, err := c.PostWithID("confirm", "lost-reply"); done <- err }()
	select {
	case <-committedOnNode:
	case <-time.After(5 * time.Second):
		t.Fatal("not published")
	}
	// The owner has no response to trigger its wake-up. Its durable cursor
	// must discover the commit before a client retries the operation.
	var committed contracts.Message
	select {
	case msg := <-observer:
		committed = msg.Message
	case <-time.After(3 * time.Second):
		t.Fatal("committed event lost with response")
	}
	go w.Close()
	select {
	case err := <-done:
		var lost *rpc.Error
		if !errors.As(err, &lost) || lost.Code != cluster.UnknownOutcome {
			t.Fatal("missing unknown result", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("lost call stayed pending")
	}
	unblock()
	d.wait(t, func(s map[string]cluster.Status) bool { return len(s) == 0 })
	again, err := c.PostWithID("confirm", "lost-reply")
	if err != nil || again.Message != committed {
		t.Fatal(err, again, committed)
	}
	q := sendDTO(committed.OperationID)
	if err := c.Chat().Send(&q, &contracts.Message{}); err == nil || !strings.Contains(err.Error(), "operation ID") {
		t.Fatal("operation conflict", err)
	}
	var h contracts.History
	if err := c.Chat().History(&contracts.HistoryRequest{}, &h); err != nil || len(h.Messages) != 1 || h.Messages[0] != committed {
		t.Fatal(err, h)
	}
	select {
	case duplicate := <-observer:
		t.Fatal("duplicate publication after retry", duplicate)
	case <-time.After(250 * time.Millisecond):
	}
}
