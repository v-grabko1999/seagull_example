package integration

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	channelimpl "github.com/v-grabko1999/seagull-rpc/channel/seagull"
	"github.com/v-grabko1999/seagull-rpc/channel/seagull/transport"
	"github.com/v-grabko1999/seagull-rpc/channel/seagull/transport/quic"
	"github.com/v-grabko1999/seagull-rpc/channel/seagull/transport/ws"
	"github.com/v-grabko1999/seagull-rpc/cluster"
	nodeseagull "github.com/v-grabko1999/seagull-rpc/cluster/nodehost/seagull"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	rpcserver "github.com/v-grabko1999/seagull-rpc/server"
	"github.com/v-grabko1999/seagull_example/contracts"
	api "github.com/v-grabko1999/seagull_example/internal/generated/server"
	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/internal/service"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

// Reject additional channels until the test has sent an RPC through the
// original WS connection. Let the next server retry use the real provider.
type gatedProvider struct {
	transport.Provider
	rejected, allow chan struct{}
	once            sync.Once
}

type gatedRuntime struct {
	transport.ClientRuntime
	gate *gatedProvider
}

func (p *gatedProvider) StartClient(ctx context.Context, opts transport.ClientOptions) (transport.ClientRuntime, error) {
	r, err := p.Provider.StartClient(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &gatedRuntime{r, p}, nil
}

func (r *gatedRuntime) AcceptAdditional(ctx context.Context, signal transport.Signaler) (transport.FrameConn, error) {
	select {
	case <-r.gate.allow:
		return r.ClientRuntime.(transport.ClientAcceptor).AcceptAdditional(ctx, signal)
	default:
		r.gate.once.Do(func() { close(r.gate.rejected) })
		return nil, errors.New("test temporarily denies QUIC")
	}
}

func TestMixedChatAndNodeUpgradeRetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	accepted := make(chan *rpcserver.Session, 2)
	d := startCluster(t, server.Options{OnSession: func(s *rpcserver.Session) { accepted <- s }})
	inbox := make(chan testkit.Event, 4)
	native, err := testkit.Dial(d.url, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(native.Close)
	browser, err := testkit.DialTransport(d.url, func(m testkit.Event) { inbox <- m }, channelimpl.WebRTC)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(browser.Close)
	for c, name := range map[*testkit.Client]string{native: "Wails", browser: "Browser"} {
		if _, err = c.Enter(name, "only-for-this-test", true); err != nil {
			t.Fatal(err)
		}
	}
	peers := make(map[string]*rpcserver.Session)
	for range 2 {
		select {
		case s := <-accepted:
			peers[s.ID()] = s
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	for c, want := range map[*testkit.Client]string{native: channelimpl.QUIC, browser: channelimpl.WebRTC} {
		s := c.Conn.Session()
		peer := peers[s.ID()]
		if peer == nil {
			t.Fatal("no matching server session")
		}
		for {
			local := s.Stats()
			remote := peer.Stats()
			if local.Transport == want && remote.Transport == want && local.Epoch > 0 && local.Epoch == remote.Epoch {
				plain := rpc.CompressionStat{Known: true, Enabled: true, Algorithm: "zstd"}
				if local, remote := s.Endpoint().CompressionStats(), peer.Endpoint().CompressionStats(); local != plain || remote != plain {
					t.Fatalf("%s compression: client=%+v gateway=%+v", want, local, remote)
				}
				break
			}
			select {
			case <-ctx.Done():
				t.Fatalf("want %s, got %s/%s", want, s.Stats().Transport, peer.Stats().Transport)
			case <-time.After(10 * time.Millisecond):
			}
		}
	}

	cred, err := d.credential("primary", "chat")
	if err != nil {
		t.Fatal(err)
	}
	cfg, providers, err := nodeseagull.Settings(d.url, cred)
	if err != nil {
		t.Fatal(err)
	}
	_ = providers
	gate := &gatedProvider{Provider: quic.New(quic.Config{ID: "quic", Mode: quic.ICE, IncludeLoopback: true, HostOnly: true}), rejected: make(chan struct{}), allow: make(chan struct{})}
	dialer := channelimpl.NewClient(channelimpl.ClientConfig{URL: "ws" + strings.TrimPrefix(d.url, "http") + "/nodes", SignPub: cred.PublicKey, KeyID: "seagull-nodes", DisableResumption: true, Providers: []transport.Provider{ws.New(ws.Config{URL: "ws" + strings.TrimPrefix(d.url, "http") + "/nodes"}), gate}})
	services, release, err := api.NodeBuilders()["chat"](ctx, service.WithDatabase("chat", d.db))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	w, err := cluster.NewWorker(api.ApplicationVersion, 4, services...).Connect(ctx, cfg, dialer)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	select {
	case <-gate.rejected:
	case <-ctx.Done():
		t.Fatal("no server offer")
	}
	s := w.Session()
	checkNode := func(status cluster.Status) {
		t.Helper()
		off := rpc.CompressionStat{Known: true, Algorithm: "off"}
		if local := s.Endpoint().CompressionStats(); local != off || status.Compression != off {
			t.Fatalf("%s compression: worker=%+v gateway=%+v", status.Transport, local, status.Compression)
		}
	}
	before := d.cfg.Gateway.Nodes()["primary"]
	checkNode(before)
	if before.SessionID != s.ID() || before.Transport != channelimpl.WS || before.TransportEpoch != 0 || s.Stats().Transport != channelimpl.WS {
		t.Fatal("worker lost WS during failed negotiation")
	}
	post := func(body string) {
		t.Helper()
		calls := d.calls().chat
		sent, err := native.Post(body)
		if err != nil || d.calls().chat != calls+1 {
			t.Fatal("remote send", err)
		}
		select {
		case got := <-inbox:
			if got.Body != sent.Body || got.ID != sent.ID || got.Author != "Wails" {
				t.Fatal(got)
			}
		case <-ctx.Done():
			t.Fatal("missing WebRTC broadcast")
		}
	}
	post("worker on WebSocket")
	close(gate.allow)
	for {
		now := d.cfg.Gateway.Nodes()["primary"]
		if now.SessionID != before.SessionID || w.Session() != s {
			t.Fatal("node rejoined instead of upgrading")
		}
		local := s.Stats()
		if now.Transport == channelimpl.QUIC && local.Transport == channelimpl.QUIC && local.Epoch > before.TransportEpoch && local.Epoch == now.TransportEpoch {
			checkNode(now)
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("server did not retry QUIC")
		case <-time.After(10 * time.Millisecond):
		}
	}
	post("worker on QUIC")
	var history contracts.History
	if err := browser.Chat().History(&contracts.HistoryRequest{}, &history); err != nil || len(history.Messages) != 2 {
		t.Fatal(err, history)
	}
	recipients, err := native.Recipients()
	if err != nil || len(recipients) != 1 {
		t.Fatal(err, recipients)
	}
	if _, err = native.SendDirect(ctx, recipients[0].ID, "private", "mixed-transport"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-inbox:
		if got.Body != "private" || got.Recipient != "Browser" {
			t.Fatal(got)
		}
	case <-ctx.Done():
		t.Fatal("missing mixed private delivery")
	}
}
