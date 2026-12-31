package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	channelimpl "github.com/v-grabko1999/seagull-rpc/channel/seagull"
	"github.com/v-grabko1999/seagull-rpc/cluster"
	"github.com/v-grabko1999/seagull-rpc/dev"
	rpcserver "github.com/v-grabko1999/seagull-rpc/server"
	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

// Separate providers force both remote sides through the real OTLP receiver.
// Sharing a provider or assuming the worker is already on QUIC hides broken
// propagation when a server changes the transport after bootstrap.
func TestDeveloperTraceOutbox(t *testing.T) {
	// Exporters flush during cleanup, after testing has canceled t.Context.
	// Keep their receiver alive until the exporters and cluster have stopped.
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	viewer, err := dev.Start(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := viewer.Close(); err != nil {
			t.Error(err)
		}
	})
	sessions := make(chan *rpcserver.Session, 1)
	d := startClusterContext(t, viewer.Context(), server.Options{OnSession: func(s *rpcserver.Session) {
		sessions <- s
	}})
	exporter := func() *dev.Runtime {
		rt, err := dev.Export(ctx, viewer.URL()+"/v1/traces")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := rt.Close(); err != nil {
				t.Error(err)
			}
		})
		return rt
	}
	worker, err := d.worker(exporter().Context(), "dev-chat", "chat", 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = worker.Close() })
	d.wait(t, func(nodes map[string]cluster.Status) bool { return nodes["dev-chat"].Transport == channelimpl.QUIC })
	got := make(chan testkit.Event, 32)
	blocked, release := make(chan struct{}, 1), make(chan struct{})
	var hold atomic.Bool
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	c, err := testkit.DialTransportContext(exporter().Context(), d.url, func(e testkit.Event) {
		if hold.Load() {
			select {
			case blocked <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-t.Context().Done():
				return
			}
		}
		got <- e
	}, "ws")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	const name, pass, body, op, conflictBody = "private_login", "private-password", "private message", "private-operation", "other private message"
	profile, err := c.Enter(name, pass, true)
	if err != nil {
		t.Fatal(err)
	}
	rawSessionID := c.Conn.Session().ID()
	rawNodeSessionID := worker.Session().ID()
	remote := waitForServerSession(t, sessions, rawSessionID)
	userID, role := remote.Endpoint().Meta().PrincipalID, string(remote.GetRole())
	if len(userID) != 32 || userID == name || role == "" {
		t.Fatal("login did not establish opaque identity and role")
	}
	sum := sha256.Sum256([]byte("seagull.session\x00" + rawSessionID))
	sessionID := hex.EncodeToString(sum[:16])
	viewer.ResetMetrics()
	post, err := c.PostWithID(body, op)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-got:
		if event.Message.ID != post.Message.ID {
			t.Fatal("incorrect notification")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no callback")
	}
	read := func(path string, v any) {
		t.Helper()
		res, err := http.Get(viewer.URL() + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("inspector %s: %d %v", path, res.StatusCode, err)
		}
		for _, s := range []string{name, pass, body, conflictBody, op, profile.Ticket, rawSessionID, rawNodeSessionID} {
			if s != "" && bytes.Contains(raw, []byte(s)) {
				t.Fatal("private value in trace")
			}
		}
		if err = json.Unmarshal(raw, v); err != nil {
			t.Fatal(err)
		}
	}
	type call struct {
		ID, Parent, Side, Kind, Method, Transport, Node, SessionID, UserID, Role, ErrorID string
		DurationNS                                                                        int64
		Steps                                                                             []struct {
			Stage      string
			DurationNS int64
		}
	}
	var index struct {
		Traces []struct {
			ID, Method         string
			Callbacks, Related int
		}
	}
	var trace struct {
		Summary struct{ SessionID, UserID, Role, ErrorID, Node string }
		Spans   []call
	}
	paths := map[string]string{
		"client/client/Chat.Send":       "",
		"server/server/Chat.Send":       "client/client/Chat.Send",
		"gateway.node/client/Chat.Send": "server/server/Chat.Send",
		"node/server/Chat.Send":         "gateway.node/client/Chat.Send",
		"server/client/Inbox.Receive":   "server/server/Chat.Send",
		"client/server/Inbox.Receive":   "server/client/Inbox.Receive",
	}
	deadline := time.Now().Add(6 * time.Second)
	for {
		read("/api/traces", &index)
		found := map[string]call{}
		byID := map[string]call{}
		for _, root := range index.Traces {
			if root.Method != "Chat.Send" {
				continue
			}
			read("/api/traces/"+root.ID, &trace)
			for _, s := range trace.Spans {
				found[s.Side+"/"+s.Kind+"/"+s.Method] = s
				byID[s.ID] = s
			}
			break
		}
		complete := true
		for key, want := range paths {
			if found[key].ID == "" || found[key].DurationNS <= 0 {
				complete = false
				continue
			}
			s := found[key]
			// The authenticated BeforeRoute starts a child admission span.
			for range 10 {
				if s.Parent == "" || s.Parent == found[want].ID {
					break
				}
				s = byID[s.Parent]
			}
			if s.Parent != found[want].ID {
				complete = false
			}
		}
		if complete {
			for key := range paths {
				s := found[key]
				carrier := "ws"
				if strings.HasPrefix(key, "gateway.node/") || strings.HasPrefix(key, "node/") {
					carrier = "quic"
				}
				if s.Transport != carrier {
					t.Fatalf("%s carrier %q, want %q", key, s.Transport, carrier)
				}
				names := map[string]bool{}
				for _, v := range s.Steps {
					names[v.Stage] = true
				}
				for _, phase := range []string{"seal", "open", "encode", "decode", "frame.write", "rpc"} {
					if !names[phase] {
						t.Fatalf("%s missing %s. stages %v", key, phase, names)
					}
				}
				if s.Kind == "client" && !names["exchange"] {
					t.Fatalf("missing exchange on %s", key)
				}
			}
			if found["server/server/Chat.Send"].Node != "dev-chat" {
				t.Fatal("wrong node")
			}
			for _, key := range []string{"server/server/Chat.Send", "node/server/Chat.Send"} {
				span := found[key]
				if span.SessionID != sessionID || span.UserID != userID || span.Role != role {
					t.Fatalf("%s identity session=%q user=%q role=%q", key, span.SessionID, span.UserID, span.Role)
				}
			}
			if trace.Summary.SessionID != sessionID || trace.Summary.UserID != userID || trace.Summary.Role != role || trace.Summary.Node != "dev-chat" {
				t.Fatalf("summary identity: %+v", trace.Summary)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("incomplete or disconnected request tree: %+v", found)
		}
		time.Sleep(25 * time.Millisecond)
	}
	// Login itself starts before the verified identity is attached. Its server
	// span must still identify the same logical session without exposing it.
	deadline = time.Now().Add(6 * time.Second)
	for {
		read("/api/traces", &index)
		foundLogin := false
		for _, root := range index.Traces {
			if root.Method != "Accounts.Login" {
				continue
			}
			read("/api/traces/"+root.ID, &trace)
			for _, span := range trace.Spans {
				if span.Method == "Accounts.Login" && span.Side == "server" && span.Kind == "server" && span.SessionID == sessionID {
					foundLogin = true
				}
			}
		}
		if foundLogin {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("login trace missing gateway session reference")
		}
		time.Sleep(25 * time.Millisecond)
	}
	// A conflicting replay reaches the worker and produces a genuine error.
	if _, err := c.PostWithID(conflictBody, op); err == nil {
		t.Fatal("conflicting operation succeeded")
	}
	type logRow struct{ Level, Message, Service, Method, SessionID, UserID, Role, ErrorID, Node, TraceID, SpanID, Transport, Side string }
	var logRows []logRow
	var inventory []struct{ ID, Side, UserID, Role string }
	deadline = time.Now().Add(10 * time.Second)
	var matchedSince time.Time
	for {
		read("/api/traces", &index)
		read("/api/logs", &logRows)
		read("/api/sessions", &inventory)
		var errorID string
		for _, root := range index.Traces {
			if root.Method != "Chat.Send" {
				continue
			}
			read("/api/traces/"+root.ID, &trace)
			var gatewayError, nodeError string
			for _, span := range trace.Spans {
				if span.Side == "server" && span.Kind == "server" && span.Method == "Chat.Send" {
					gatewayError = span.ErrorID
				}
				if span.Side == "node" && span.Kind == "server" && span.Method == "Chat.Send" && span.ErrorID != "" {
					if span.SessionID != sessionID || span.UserID != userID || span.Role != role {
						t.Fatal("error span lost authenticated identity")
					}
					nodeError = span.ErrorID
				}
			}
			if nodeError != "" && gatewayError == nodeError && trace.Summary.ErrorID == nodeError {
				errorID = nodeError
			}
		}
		matchedLogs, matchedSession := 0, false
		for _, row := range logRows {
			if errorID == "" || row.ErrorID != errorID {
				continue
			}
			matchedLogs++
			if row.SessionID != sessionID || row.UserID != userID || row.Role != role || row.Node != "dev-chat" || row.TraceID == "" || row.SpanID == "" {
				t.Fatalf("error log lost correlation: %+v", row)
			}
		}
		for _, item := range inventory {
			if item.ID == sessionID && item.Side == "server" && item.UserID == userID && item.Role == role {
				matchedSession = true
			}
		}
		if errorID != "" && matchedLogs > 1 {
			t.Fatalf("duplicate error logs for one ErrorID: %d", matchedLogs)
		}
		if errorID != "" && matchedLogs == 1 && matchedSession {
			if matchedSince.IsZero() {
				matchedSince = time.Now()
			} else if time.Since(matchedSince) >= 300*time.Millisecond {
				break
			}
		} else {
			matchedSince = time.Time{}
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing error correlation: error=%q logs=%d session=%v", errorID, matchedLogs, matchedSession)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if os.Getenv("SEAGULL_TEST_DEV_BROWSER") != "1" {
		return
	}

	// Block one callback while new events accumulate. The real outbox then
	// sends a batch, linking later producer traces to the delivery trace.
	hold.Store(true)
	if _, err := c.PostWithID(body, op+"-batch0"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("callback did not block")
	}
	for i := 1; i <= 5; i++ {
		if _, err := c.PostWithID(body, fmt.Sprintf("%s-batch%d", op, i)); err != nil {
			t.Fatal(err)
		}
	}
	releaseOnce.Do(func() { close(release) })
	var direct, linked string
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		read("/api/traces", &index)
		for _, root := range index.Traces {
			if root.Method != "Chat.Send" {
				continue
			}
			if root.Callbacks > 0 {
				direct = root.ID
			}
			if root.Related > 0 && root.Callbacks == 0 {
				linked = root.ID
			}
		}
		if direct != "" && linked != "" && direct != linked {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if direct == "" || linked == "" || direct == linked {
		t.Fatal("missing direct and linked outbox traces")
	}
	shots := os.Getenv("SEAGULL_DEV_SHOTS")
	if shots != "" {
		shots, err = filepath.EvalSymlinks(shots)
		if err != nil {
			t.Fatal("screenshot directory:", err)
		}
		tmp, e := filepath.EvalSymlinks(os.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		rel, e := filepath.Rel(tmp, shots)
		if e != nil || !filepath.IsLocal(rel) || rel == "." {
			t.Fatal("SEAGULL_DEV_SHOTS must be an existing temporary subdirectory")
		}
		info, e := os.Stat(shots)
		if e != nil || !info.IsDir() {
			t.Fatal("SEAGULL_DEV_SHOTS must be a directory")
		}
	}
	private, err := json.Marshal([]string{name, pass, body, conflictBody, op, profile.Ticket, rawSessionID, rawNodeSessionID})
	if err != nil {
		t.Fatal(err)
	}
	browserCtx, browserCancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer browserCancel()
	cmd := exec.CommandContext(browserCtx, "node", "../dev-panel.mjs", viewer.URL(), direct, linked)
	cmd.Env = append(os.Environ(), "SEAGULL_DEV_PRIVATE="+string(private), "SEAGULL_DEV_SHOTS="+shots)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Chromium dev panel: %v\n%s", err, out)
	}
}
