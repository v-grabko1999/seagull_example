package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull-rpc/appdata"
	channelimpl "github.com/v-grabko1999/seagull-rpc/channel/seagull"
	"github.com/v-grabko1999/seagull-rpc/cluster"
	rpcserver "github.com/v-grabko1999/seagull-rpc/server"
	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/seagull"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

// Pin capabilities, not the active channel. Only the server may initiate
// a switch, and a failed upgrade must never turn into a WS measurement.
type benchLinks struct {
	client, node string
	mu           sync.Mutex
	accepted     map[string]*rpcserver.Session
	clients      []*testkit.Client
}

func (l *benchLinks) track(s *rpcserver.Session) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.accepted[s.ID()] = s
}

func benchCluster(b *testing.B, local, byUser bool) *demoCluster {
	b.Helper()
	profile := os.Getenv("SEAGULL_BENCH_TRANSPORT")
	if profile == "" {
		profile = channelimpl.WS
	}
	node := os.Getenv("SEAGULL_BENCH_NODE_TRANSPORT")
	if node == "" {
		node = profile
	}
	for _, p := range []string{profile, node} {
		switch p {
		case "ws", "webrtc", "quic":
		default:
			b.Fatalf("unsupported transport %q", p)
		}
	}
	links := &benchLinks{client: profile, node: node, accepted: make(map[string]*rpcserver.Session)}
	options := server.Options{Local: local, ByUser: byUser, OnSession: links.track}
	if root := os.Getenv("SEAGULL_BENCH_SIGNER_DIR"); root != "" {
		if !filepath.IsAbs(root) {
			b.Fatal("SEAGULL_BENCH_SIGNER_DIR must be absolute")
		}
		root, err := filepath.EvalSymlinks(root)
		if err != nil {
			b.Fatal(err)
		}
		tmp, err := filepath.EvalSymlinks("/tmp")
		if err != nil {
			b.Fatal(err)
		}
		rel, err := filepath.Rel(tmp, root)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			b.Fatal("SEAGULL_BENCH_SIGNER_DIR must identify an isolated directory under /tmp")
		}
		pin, err := seagull.ServerPublicKey()
		if err != nil {
			b.Fatal(err)
		}
		signer, err := appdata.LoadServerKey(filepath.Join(root, ".seagull"), pin)
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { clear(signer.Key) })
		options.Signer = &signer
	}
	d := startCluster(b, options)
	d.bench = links
	return d
}

func (d *demoCluster) nodeTransport() string {
	if d.bench == nil {
		return channelimpl.QUIC
	}
	return d.bench.node
}

func (d *demoCluster) connect(receive func(testkit.Event)) (*testkit.Client, error) {
	if d.bench == nil {
		return dialWS(d.url, receive)
	}
	var c *testkit.Client
	var err error
	if d.publicKey != nil {
		c, err = testkit.DialTransportPinned(context.Background(), d.url, receive, d.bench.client, d.publicKey)
	} else {
		c, err = testkit.DialTransport(d.url, receive, d.bench.client)
	}
	if err == nil {
		d.bench.clients = append(d.bench.clients, c)
	}
	return c, err
}

type linkState struct {
	sessions map[string]uint64
	nodes    map[string]cluster.Status
}

func (d *demoCluster) links(wantNodes int) (linkState, error) {
	l := d.bench
	state := linkState{sessions: map[string]uint64{}}
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, c := range l.clients {
		s := c.Conn.Session()
		if s == nil || s.Context().Err() != nil {
			return state, fmt.Errorf("client %d disconnected", i)
		}
		peer := l.accepted[s.ID()]
		if peer == nil || peer.Context().Err() != nil {
			return state, fmt.Errorf("client %d missing on server", i)
		}
		local := s.Stats()
		remote := peer.Stats()
		if local.Transport != l.client || remote.Transport != l.client || local.Epoch != remote.Epoch {
			return state, fmt.Errorf("client %d has %s/%s at epochs %d/%d, want %s", i, local.Transport, remote.Transport, local.Epoch, remote.Epoch, l.client)
		}
		state.sessions[s.ID()] = local.Epoch
	}
	if d.cfg.Gateway != nil {
		state.nodes = d.cfg.Gateway.Nodes()
	}
	if len(state.nodes) != wantNodes {
		return state, fmt.Errorf("registered nodes %d, want %d", len(state.nodes), wantNodes)
	}
	for id, n := range state.nodes {
		if n.Transport != l.node {
			return state, fmt.Errorf("node %s has %s, want %s", id, n.Transport, l.node)
		}
	}
	return state, nil
}

// Invoke before the timed section and call the returned check after StopTimer.
// An epoch change catches fallback and re-upgrade to the same transport.
func (d *demoCluster) stableLinks(b *testing.B, nodes int) func() {
	b.Helper()
	until := time.Now().Add(45 * time.Second)
	before, err := d.links(nodes)
	for err != nil {
		if time.Now().After(until) {
			b.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
		before, err = d.links(nodes)
	}
	return func() {
		b.Helper()
		after, err := d.links(nodes)
		if err != nil {
			b.Fatal(err)
		}
		for id, epoch := range before.sessions {
			if now, ok := after.sessions[id]; !ok || now != epoch {
				b.Fatal("client session or channel changed")
			}
		}
		for id, n := range before.nodes {
			now := after.nodes[id]
			if now.SessionID != n.SessionID || now.TransportEpoch != n.TransportEpoch {
				b.Fatalf("node %s rejoined or changed channel", id)
			}
		}
	}
}
