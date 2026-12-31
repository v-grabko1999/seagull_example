package integration

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull-rpc/cluster"
	"github.com/v-grabko1999/seagull-rpc/cluster/nodehost"
	nodeseagull "github.com/v-grabko1999/seagull-rpc/cluster/nodehost/seagull"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
	api "github.com/v-grabko1999/seagull_example/internal/generated/server"
	"github.com/v-grabko1999/seagull_example/internal/service"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

const committedWithoutReply = 73

// The child runs the generated Chat tree, including its own SQLite pool.
// Exit after a successful handler but before the RPC result is encoded.
// In particular no Close, publication wake-up or graceful drain is possible.
func crashAfterSend(t *testing.T, dir string) {
	credential, err := nodehost.Read(filepath.Join(dir, "crash.json"))
	if err != nil {
		t.Fatal(err)
	}
	settings, options, err := nodeseagull.Settings(os.Getenv("SEAGULL_TEST_CRASH_SERVER"), credential)
	if err != nil {
		t.Fatal(err)
	}
	services, closeTree, err := api.NodeBuilders()["chat"](t.Context(), service.WithDatabase("chat", filepath.Join(dir, "profiles.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer closeTree()
	bound := rpc.ServiceFunc(func(r *rpc.Registry) {
		for _, service := range services {
			service.RegisterRPC(r)
		}
		r.AfterSuccess("Chat.Send", func() { os.Exit(committedWithoutReply) })
	})
	node := cluster.NewWorker(api.ApplicationVersion, 1, bound)
	conn, err := node.Connect(t.Context(), settings, options())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	<-time.After(15 * time.Second)
	t.Fatal("child didn't receive Chat.Send")
}

func TestWorkerCrashAfterCommit(t *testing.T) {
	if dir := os.Getenv("SEAGULL_TEST_CRASH_DIR"); dir != "" {
		crashAfterSend(t, dir)
		return
	}
	verifyClusterCleanup(t)
	d := newDemoCluster(t, false)
	c := d.dial(t, "Olesya", nil)
	events := make(chan testkit.Event, 4)
	d.dial(t, "Witness", func(m testkit.Event) { events <- m })
	if _, err := d.credential("crash", "chat"); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, binary, "-test.run=^TestWorkerCrashAfterCommit$")
	child.Env = append(os.Environ(), "SEAGULL_TEST_CRASH_DIR="+d.dir, "SEAGULL_TEST_CRASH_SERVER="+d.url)
	child.Stderr, child.Stdout = os.Stderr, os.Stderr
	if err = child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if child.ProcessState == nil {
			cancel()
			_ = child.Wait()
		}
	}()
	d.wait(t, func(nodes map[string]cluster.Status) bool {
		node, connected := nodes["crash"]
		return connected && node.Transport == "quic" && node.TransportEpoch > 0
	})
	q := sendDTO("crash-after-commit")
	var result contracts.Message
	err = c.Conn.Call(ctx, "Chat.Send", &q, &result)
	var lost *rpc.Error
	if !errors.As(err, &lost) || lost.Code != cluster.UnknownOutcome {
		t.Fatalf("expected unknown outcome, got %v (%+v)", err, result)
	}
	var exit *exec.ExitError
	if err = child.Wait(); !errors.As(err, &exit) || exit.ExitCode() != committedWithoutReply {
		t.Fatalf("worker did not exit at the commit barrier: %v", err)
	}
	d.wait(t, func(nodes map[string]cluster.Status) bool { return len(nodes) == 0 })
	var committed contracts.Message
	select {
	case m := <-events:
		committed = m.Message
		if committed.OperationID != q.OperationID || committed.ID < 1 || committed.Author != "Olesya" {
			t.Fatalf("unexpected event after node death: %+v", committed)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("gateway failed to deliver the committed event before retry")
	}

	// Only the caller may choose to repeat the operation. Another process
	// must see the original receipt and history, including the original ID.
	d.join(t, "replacement", 1, "chat-video")
	start := d.calls()
	if err = c.Chat().Send(&q, &result); err != nil || result != committed {
		t.Fatalf("retry on another node: %+v, %v; want %+v", result, err, committed)
	}
	var history contracts.History
	if err = c.Chat().History(&contracts.HistoryRequest{}, &history); err != nil ||
		len(history.Messages) != 1 || history.Messages[0] != committed {
		t.Fatal(history, err)
	}
	d.expect(t, start, 0, 2)
	select {
	case duplicate := <-events:
		t.Fatalf("duplicate broadcast after retry: %+v", duplicate)
	case <-time.After(250 * time.Millisecond):
	}
	db, err := sql.Open("sqlite", d.db)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var integrity string
	if err = db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatal(integrity, err)
	}
}
