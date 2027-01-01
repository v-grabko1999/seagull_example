package integration

import (
	rpcclient "github.com/seagull-rpc/seagull-rpc/client"
	"github.com/seagull-rpc/seagull_example/test/testkit"
	"testing"
)

func versionServer(t *testing.T) (string, func() uint64) {
	t.Helper()
	d := newDemoCluster(t, false)
	d.join(t, "compat", 2, "chat-video")
	return d.url, func() uint64 { return d.cfg.Gateway.Nodes()["compat"].Calls }
}

func versionConn(c *testkit.Client) *rpcclient.Client { return c.Conn }
