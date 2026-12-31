package client

import (
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	rpcclient "github.com/v-grabko1999/seagull-rpc/client"
	"github.com/v-grabko1999/seagull_example/internal/node"
	"github.com/v-grabko1999/seagull_example/internal/server"
)

func versionServer(t *testing.T) (string, func() uint64) {
	t.Helper()
	cfg, err := node.Load(t.TempDir(), []string{"compat"})
	if err != nil {
		t.Fatal(err)
	}
	h, stop, err := server.WithNodes(t.Context(), http.NotFoundHandler(), filepath.Join(t.TempDir(), "compat.db"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop() })
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	cc, dial, err := node.Settings(srv.URL, node.Credential{ID: "compat", Token: cfg.Members["compat"], PublicKey: cfg.Key.Public().(ed25519.PublicKey)})
	if err != nil {
		t.Fatal(err)
	}
	n, err := node.Worker(2).Connect(t.Context(), cc, dial())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	return srv.URL, func() uint64 { return cfg.Gateway.Nodes()["compat"].Calls }
}

func versionConn(c *Client) *rpcclient.Client { return c.conn }
