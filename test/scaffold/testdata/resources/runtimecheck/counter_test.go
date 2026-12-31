package runtimecheck

import (
	"crypto/ed25519"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"example.org/resources/contracts"
	native "example.org/resources/internal/generated/clients/native"
	observer "example.org/resources/internal/generated/clients/observer"
	api "example.org/resources/internal/generated/server"
	"example.org/resources/internal/server"
	"example.org/resources/internal/service"
	"github.com/v-grabko1999/seagull-rpc/channel/seagull"
	"github.com/v-grabko1999/seagull-rpc/channel/seagull/rotation"
	"github.com/v-grabko1999/seagull-rpc/client"
	"github.com/v-grabko1999/seagull-rpc/cluster"
	"github.com/v-grabko1999/seagull-rpc/cluster/nodehost"
	nodeseagull "github.com/v-grabko1999/seagull-rpc/cluster/nodehost/seagull"
	"github.com/v-grabko1999/seagull-rpc/rpc"
)

func TestDistinctAndShared(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	h, stop, err := server.New(t.Context(), rotation.Signer{Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stop(); err != nil {
			t.Error(err)
		}
	}()
	host := httptest.NewServer(h)
	defer host.Close()
	dial := func() *client.Client {
		c, err := client.New(seagull.NewClient(seagull.ClientConfig{URL: "ws" + strings.TrimPrefix(host.URL, "http") + "/rpc", Upgrade: "ws", SignPub: pub, KeyID: "local"}))
		if err != nil {
			t.Fatal(err)
		}
		if err = c.Start(t.Context(), client.Config{}); err != nil {
			c.Close()
			t.Fatal(err)
		}
		return c
	}
	a, b := dial(), dial()
	defer a.Close()
	defer b.Close()
	plain := rpc.CompressionStat{Known: true, Algorithm: "zstd", Enabled: true}
	if got := a.Session().Endpoint().CompressionStats(); got != plain {
		t.Fatalf("generated server: client compression %+v, want %+v", got, plain)
	}
	left := native.New(a).Left()
	right := observer.New(b).Right()
	check := func(next func(*contracts.In, *contracts.Out) error, want string) {
		t.Helper()
		var out contracts.Out
		if err := next(&contracts.In{}, &out); err != nil || out.Value != want {
			t.Fatal(want, out, err)
		}
	}
	check(left.Next, "1/1")
	check(right.Next, "1/2")
	check(left.Next, "2/3")

	authority, err := nodeseagull.OpenWithSigner(".seagull", api.NodeProfiles(), &rotation.Signer{Key: key})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "test.node.json")
	if err = authority.Issue("both", "worker", path); err != nil {
		t.Fatal(err)
	}
	cred, err := nodehost.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, dialer, err := nodeseagull.SettingsFor(host.URL, cred, "ws")
	if err != nil {
		t.Fatal(err)
	}
	services, release, err := api.BuildNodeBoth(t.Context(), service.NewFactory("both"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := release(); err != nil {
			t.Error(err)
		}
	}()
	worker, err := cluster.NewWorker(api.ApplicationVersion, 2, services...).Connect(t.Context(), cfg, dialer())
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	off := rpc.CompressionStat{Known: true, Algorithm: "off"}
	if got := worker.Session().Endpoint().CompressionStats(); got != off {
		t.Fatalf("generated server: node compression %+v, want %+v", got, off)
	}
	// The server has already counted three. A fresh pair of counters proves
	// the new worker executes both methods and shares its own total.
	check(right.Next, "1/1")
	check(left.Next, "1/2")
	check(right.Next, "2/3")
}
