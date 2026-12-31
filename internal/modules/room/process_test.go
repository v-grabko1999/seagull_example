package room_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	chatroom "github.com/v-grabko1999/seagull_example/internal/modules/room"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
	"github.com/v-grabko1999/seagull_example/internal/storages/db_sql"
)

type processResult struct {
	Shared   chatroom.Message
	Unique   chatroom.Message
	Fresh    bool
	Messages []chatroom.Message
}

// TestRoomProcessHelper is executed in a separate OS process by TestRoomProcesses.
func TestRoomProcessHelper(t *testing.T) {
	mode := os.Getenv("SEAGULL_ROOM_PROCESS_MODE")
	if mode == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db, err := dbsql.OpenNode(ctx, os.Getenv("SEAGULL_ROOM_PROCESS_DB"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	room := chatroom.New(db)
	fmt.Println("ready")
	if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	var result processResult
	switch mode {
	case "write":
		result.Shared, result.Fresh, err = room.Add(ctx, "grant", "a", "shared", "same")
		if err == nil {
			result.Unique, _, err = room.Add(ctx, "grant", "a", "unique-"+os.Getenv("SEAGULL_ROOM_PROCESS_INDEX"), "body")
		}
	case "crash":
		_, _, err = room.Add(ctx, "grant", "a", "crash", "committed")
		if err == nil {
			os.Exit(73)
		} // SQLite commit completed; no response or deferred cleanup.
	case "read":
		for range 100 {
			result.Messages, err = room.Since(ctx, 0, 1000)
			if err != nil {
				break
			}
		}
	case "snapshot":
		result.Messages, err = room.Since(ctx, 0, 1000)
	default:
		t.Fatal("unknown helper mode")
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		t.Fatal(err)
	}
}

type roomProcess struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *bufio.Reader
	stderr strings.Builder
}

func startRoomProcess(t *testing.T, ctx context.Context, path, mode string, index int) *roomProcess {
	t.Helper()
	p := &roomProcess{}
	p.cmd = exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRoomProcessHelper$")
	p.cmd.Env = append(os.Environ(), "SEAGULL_ROOM_PROCESS_MODE="+mode, "SEAGULL_ROOM_PROCESS_DB="+path, "SEAGULL_ROOM_PROCESS_INDEX="+strconv.Itoa(index))
	var err error
	p.input, err = p.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := p.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p.output = bufio.NewReader(stdout)
	p.cmd.Stderr = &p.stderr
	if err = p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := p.output.ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatalf("helper startup: %q %v", line, err)
	}
	return p
}
func (p *roomProcess) release(t *testing.T) {
	t.Helper()
	if _, err := io.WriteString(p.input, "go\n"); err != nil {
		t.Fatal(err)
	}
	p.input.Close()
}
func (p *roomProcess) result(t *testing.T) processResult {
	t.Helper()
	var out processResult
	err := json.NewDecoder(p.output).Decode(&out)
	waitErr := p.cmd.Wait()
	if err != nil || waitErr != nil {
		t.Fatalf("helper: decode=%v wait=%v stderr=%s", err, waitErr, p.stderr.String())
	}
	return out
}
func TestRoomProcesses(t *testing.T) {
	room, db, _, _, path := setupRoom(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	const writers = 8
	ps := make([]*roomProcess, 0, writers+3)
	for i := range writers {
		ps = append(ps, startRoomProcess(t, ctx, path, "write", i))
	}
	for i := range 2 {
		ps = append(ps, startRoomProcess(t, ctx, path, "read", i))
	}
	crash := startRoomProcess(t, ctx, path, "crash", 0)
	ps = append(ps, crash)
	for _, p := range ps {
		p.release(t)
	}
	created := 0
	sharedID := 0
	for _, p := range ps[:writers] {
		res := p.result(t)
		if res.Fresh {
			created++
		}
		if sharedID == 0 {
			sharedID = res.Shared.ID
		}
		if res.Shared.ID != sharedID || res.Shared.Body != "same" || res.Unique.ID == 0 {
			t.Fatalf("inconsistent reply: %+v", res)
		}
	}
	if created != 1 {
		t.Fatalf("shared operation created %d times", created)
	}
	for _, p := range ps[writers : writers+2] {
		res := p.result(t)
		for i, m := range res.Messages {
			if m.ID != i+1 {
				t.Fatalf("reader observed gap: %+v", res.Messages)
			}
		}
	}
	if err := crash.cmd.Wait(); err == nil {
		t.Fatal("crash helper unexpectedly returned normally")
	} else if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != 73 {
		t.Fatalf("crash helper: %v %s", err, crash.stderr.String())
	}
	// Inspect the committed operation from a new OS process before retrying it.
	snapshot := startRoomProcess(t, ctx, path, "snapshot", 0)
	snapshot.release(t)
	res := snapshot.result(t)
	if len(res.Messages) != writers+2 {
		t.Fatalf("got %d messages", len(res.Messages))
	}
	crashID := 0
	for i, m := range res.Messages {
		if m.ID != i+1 {
			t.Fatalf("gap at %d: %+v", i, m)
		}
		if m.OperationID == "crash" {
			crashID = m.ID
		}
	}
	if crashID == 0 {
		t.Fatal("crashed process lost committed message")
	}
	retry, fresh, err := room.Add(ctx, "grant", "a", "crash", "committed")
	if err != nil || fresh || retry.ID != crashID {
		t.Fatalf("retry: %+v %t %v", retry, fresh, err)
	}
	if err = db.IntegrityCheck(ctx); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := dbsql.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	history, err := chatroom.New(restarted).Since(ctx, 0, 1000)
	if err != nil || len(history) != writers+2 {
		t.Fatalf("restart history: %d %v", len(history), err)
	}
	if ok, err := users.New(restarted).Active(ctx, "grant", "a"); err != nil || ok {
		t.Fatalf("stale grant after restart: %t %v", ok, err)
	}
	if err = restarted.IntegrityCheck(ctx); err != nil {
		t.Fatal(err)
	}
}
