package integration

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull-rpc/appdata"
	channelimpl "github.com/v-grabko1999/seagull-rpc/channel/seagull"
	"github.com/v-grabko1999/seagull-rpc/cluster"
	"github.com/v-grabko1999/seagull_example/internal/server"
)

// Build the worker once with a temporary identity shared by the gateway
// and browser. Measure only the calls made inside the renderer.
func TestBrowserChatDelivery(t *testing.T) {
	raw := os.Getenv("SEAGULL_BROWSER_ROUNDS")
	if raw == "" {
		t.Skip("set SEAGULL_BROWSER_ROUNDS to run the Chrome benchmark")
	}
	rounds, err := strconv.Atoi(raw)
	if err != nil || rounds < 1 {
		t.Fatal("expected a positive SEAGULL_BROWSER_ROUNDS")
	}
	dir, err := os.MkdirTemp("/tmp", "seagull-browser-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	build := exec.CommandContext(t.Context(), "node", "../prepare-bench.mjs", dir, "--node-only")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("prepare browser benchmark: %v\\n%s", err, out)
	}
	project := filepath.Join(dir, "seagull_example")
	binary := filepath.Join(project, "bin", "seagull-node-chat")
	text, err := os.ReadFile(filepath.Join(project, "seagull", "server.pub"))
	if err != nil {
		t.Fatal(err)
	}
	pin, err := appdata.ParseServerPublicKey(string(text))
	if err != nil {
		t.Fatal(err)
	}
	signer, err := appdata.LoadServerKey(filepath.Join(project, ".seagull"), pin)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(signer.Key)
	channels := []string{channelimpl.WS, channelimpl.WebRTC}
	for round := range rounds {
		for i := range channels {
			profile := channels[(round+i)%len(channels)]
			t.Run(fmt.Sprintf("round%d/%s", round+1, profile), func(t *testing.T) {
				d := startCluster(t, server.Options{Signer: &signer})
				browserDelivery(t, d, binary, strings.TrimSpace(string(text)), round+1, profile)
			})
			if t.Failed() {
				return
			}
		}
	}
}

func browserDelivery(t *testing.T, d *demoCluster, binary, pin string, round int, profile string) {
	const clients, warmup, messages = 8, 32, 512
	joinChatProcess(t, d, binary, "browser")
	d.wait(t, func(nodes map[string]cluster.Status) bool {
		return nodes["browser"].Transport == channelimpl.QUIC
	})
	before := d.cfg.Gateway.Nodes()["browser"]
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "../bench-browser.mjs", d.url, profile, pin,
		strconv.Itoa(clients), strconv.Itoa(warmup), strconv.Itoa(messages))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("Chrome run: %v\n%s", err, stderr.String())
	}
	var result struct {
		Chrome                       string
		Elapsed, RPCP95, DeliveryP95 float64
		Deliveries                   int
	}
	if err := json.Unmarshal(data, &result); err != nil || result.Chrome == "" ||
		result.Elapsed <= 0 || result.RPCP95 <= 0 || result.DeliveryP95 <= 0 || result.Deliveries != clients*messages {
		t.Fatalf("invalid browser metrics: %s (%v)", data, err)
	}
	after := d.cfg.Gateway.Nodes()["browser"]
	// Each client requests history once after login, then only Chat.Send.
	calls := after.CallsByService["Chat"] - before.CallsByService["Chat"]
	if after.SessionID != before.SessionID || after.Transport != channelimpl.QUIC ||
		after.TransportEpoch != before.TransportEpoch || calls != clients+warmup+messages {
		t.Fatalf("worker reconnected, migrated or missed calls: before=%+v after=%+v", before, after)
	}

	db, err := sql.Open("sqlite", d.db)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var rows, operations int
	var integrity string
	if err := db.QueryRowContext(ctx, "SELECT count(*), count(DISTINCT operation_id) FROM room_messages").Scan(&rows, &operations); err != nil || rows != warmup+messages || operations != rows {
		t.Fatalf("messages=%d operations=%d: %v", rows, operations, err)
	}
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatal("integrity check", integrity, err)
	}
	t.Logf("ChromeDelivery %s,%d,%s,quic,%d,%d,%d,%d,%.3f,%.3f,%.3f,%.3f",
		result.Chrome, round, profile, clients, warmup, messages, result.Deliveries,
		result.Elapsed, 1000*messages/result.Elapsed, result.RPCP95, result.DeliveryP95)
}
