package integration

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull-rpc/cluster"
	nodeseagull "github.com/v-grabko1999/seagull-rpc/cluster/nodehost/seagull"
	"github.com/v-grabko1999/seagull_example/contracts"
	api "github.com/v-grabko1999/seagull_example/internal/generated/server"
	"github.com/v-grabko1999/seagull_example/internal/service"
)

// Root ACLs and the allowed instance IDs are independent. Neither the
// public catalog nor persistence of the instance permits profile escalation.
func TestWorkerSpecifications(t *testing.T) {
	if !hasDemoProfiles() {
		t.Skip("requires the three example profiles")
	}
	profiles := api.NodeProfiles()
	want := map[string][]string{"chat": {"Chat"}, "video": {"Video"}, "chat-video": {"Chat", "Video"}}
	if !maps.EqualFunc(profiles, want, slices.Equal[[]string]) {
		t.Fatal(profiles)
	}
	d := newDemoCluster(t, false)
	path := filepath.Join(d.dir, "invalid.json")
	for _, pair := range [][2]string{{"chat", ""}, {"chat", "../1"}, {"video", "a:"}, {"Chat", "wrongCase"}, {"auth", "a"}, {"accounts", "root"}} {
		if err := d.authority.Issue(pair[0], pair[1], path); err == nil {
			t.Errorf("accepted %q", pair)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("invalid credential created", err)
	}
	cred, err := d.credential("only-chat", "chat")
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := nodeseagull.Open(filepath.Join(d.dir, "authority"), profiles)
	if err != nil {
		t.Fatal(err)
	}
	if err = reloaded.Issue("video", cred.ID, path); err == nil {
		t.Fatal("profile changed without a new credential")
	}
	services, release, err := api.NodeBuilders()["chat-video"](t.Context(), service.WithDatabase("chat-video", d.db))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	for _, test := range []struct{ capacity, roots int }{{0, 1}, {1025, 1}, {1, 2}} {
		w := cluster.NewWorker(api.ApplicationVersion, test.capacity, services[:test.roots]...)
		if c, err := d.attach(ctx, cred.ID, cred.Profile, w); err == nil {
			c.Close()
			t.Fatal("invalid announcement", test)
		}
	}
	if err := ctx.Err(); err != nil {
		t.Fatal(err)
	}
	d.join(t, cred.ID, 4, "chat")
	if nodes := d.cfg.Gateway.Nodes(); len(nodes) != 1 || nodes[cred.ID].Capacity != 4 {
		t.Fatal(nodes)
	}
}

func TestReadCommittedOnAnotherNode(t *testing.T) {
	d := newDemoCluster(t, false)
	c := d.dial(t, "Taras", nil)
	write := d.join(t, "writer", 1, "chat")
	msg, err := c.Post("saved")
	if err != nil {
		t.Fatal(err)
	}
	d.expect(t, executions{}, 0, 1)
	if err := write.Close(); err != nil {
		t.Fatal(err)
	}
	d.wait(t, func(s map[string]cluster.Status) bool { return len(s) == 0 })
	d.join(t, "reader", 1, "chat-video")
	var history contracts.History
	if err := c.Chat().History(&contracts.HistoryRequest{}, &history); err != nil || len(history.Messages) != 1 || history.Messages[0] != msg.Message {
		t.Fatal(history, err)
	}
	if nodes := d.cfg.Gateway.Nodes(); nodes["reader"].CallsByService["Chat"] != 1 {
		t.Fatal(nodes)
	}
}
