// Package client connects the Go app to the chat server.
package client

import (
	"context"
	"crypto/ed25519"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/v-grabko1999/seagull-rpc/channel/seagull"
	"github.com/v-grabko1999/seagull-rpc/channel/seagull/rotation"
	rpcclient "github.com/v-grabko1999/seagull-rpc/client"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
	clientapi "github.com/v-grabko1999/seagull_example/internal/generated/clients/wails"
)

// Client runs the desktop chat RPCs and keeps in-memory send and receipt state.
type Client struct {
	*clientapi.Client
	directID    atomic.Int64
	directMu    sync.Mutex
	directState *directSession
	pending     outbox
	conn        *rpcclient.Client
}

// Message combines a chat entry with its recipient name for direct messages.
type Message struct {
	contracts.Message
	Recipient string
}

// Inbox passes shared-room publications to the window's receive function.
type Inbox struct{ receive func(Message) }

// Receive hands a shared-room publication to the client callback if present.
func (i *Inbox) Receive(_ rpc.Request, m *contracts.InboxRequest, _ *contracts.Empty) error {
	if i.receive != nil {
		i.receive(Message{Message: m.Message})
	}
	return nil
}

// Server identifies one installation. A URL alone cannot establish trust.
type Server struct {
	URL string
	Key ed25519.PublicKey
}

// Dial opens a verified chat connection and registers receive for incoming messages.
func (s Server) Dial(receive func(Message)) (*Client, error) {
	return s.dialTransport(receive, "quic")
}

func (s Server) dialTransport(receive func(Message), profile string) (*Client, error) {
	bus, err := rpcclient.New(seagull.NewClient(seagull.ClientConfig{URL: "ws" + strings.TrimPrefix(s.URL, "http") + "/rpc", Upgrade: profile, SignPub: s.Key, KeyStore: rotation.FileStore{}, KeyID: "seagull", NegotiationTimeout: 6 * time.Second}))
	if err != nil {
		return nil, err
	}
	c := &Client{conn: bus}
	registry := rpc.NewRegistry()

	clientapi.BindInboxReceive(registry, &Inbox{receive})
	peers := rpc.NewRegistry()
	if receive != nil {
		clientapi.BindDirectMessage(peers, &directInbox{c, receive})
	}
	if err := bus.Start(context.Background(), rpcclient.Config{PeerRegistry: peers, Registry: registry}); err != nil {
		bus.Close()
		return nil, err
	}
	c.Client = clientapi.New(bus)
	return c, nil
}

// Close closes the RPC client and its session.
func (c *Client) Close() { c.conn.Close() }

// Done closes when the current connection is lost.
func (c *Client) Done() <-chan struct{} { return c.conn.Disconnected() }
