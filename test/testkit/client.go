// Package testkit drives the demo over its public RPC contracts. Tests can
// also send raw frames through Conn to check server-side validation.
package testkit

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/v-grabko1999/seagull-rpc/channel/seagull"
	"github.com/v-grabko1999/seagull-rpc/client"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
	api "github.com/v-grabko1999/seagull_example/internal/generated/clients/testkit"
)

type Event struct {
	contracts.Message
	Recipient string
}

type Client struct {
	*api.Client
	Conn    *client.Client
	receive func(Event)
}

func Dial(base string, receive func(Event)) (*Client, error) {
	return DialTransport(base, receive, "quic")
}

func DialTransport(base string, receive func(Event), capability string) (*Client, error) {
	return DialTransportContext(context.Background(), base, receive, capability)
}

// Identity retrieves a temporary laboratory server's test key.
func Identity(base string) (ed25519.PublicKey, error) {
	httpClient := http.Client{Timeout: 5 * time.Second}
	res, err := httpClient.Get(base + "/identity")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var key ed25519.PublicKey
	if err = json.NewDecoder(res.Body).Decode(&key); err != nil || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("invalid test server identity")
	}
	return key, nil
}

// DialTransportContext ties the connection and its inbound handlers to the provided lifetime.
func DialTransportContext(ctx context.Context, base string, receive func(Event), capability string) (*Client, error) {
	key, err := Identity(base)
	if err != nil {
		return nil, err
	}
	return DialTransportPinned(ctx, base, receive, capability, key)
}

// DialTransportPinned uses a caller-provided, independently trusted public pin.
func DialTransportPinned(ctx context.Context, base string, receive func(Event), capability string, key ed25519.PublicKey) (*Client, error) {
	if len(key) != ed25519.PublicKeySize {
		return nil, errors.New("invalid pinned test server identity")
	}
	conn, err := client.New(seagull.NewClient(seagull.ClientConfig{URL: "ws" + strings.TrimPrefix(base, "http") + "/rpc", Upgrade: capability, SignPub: key, KeyID: "seagull", NegotiationTimeout: 6 * time.Second}))
	if err != nil {
		return nil, err
	}
	c := &Client{Conn: conn, receive: receive}
	callbacks, peers := rpc.NewRegistry(), rpc.NewRegistry()

	api.BindInboxReceive(callbacks, c)
	if receive != nil {
		api.BindDirectMessage(peers, c)
	}
	if err := conn.Start(ctx, client.Config{Registry: callbacks, PeerRegistry: peers}); err != nil {
		conn.Close()
		return nil, err
	}
	c.Client = api.New(conn)
	return c, nil
}

func (c *Client) Close() { c.Conn.Close() }

func (c *Client) Receive(_ rpc.Request, q *contracts.InboxRequest, _ *contracts.Empty) error {
	if c.receive != nil {
		c.receive(Event{Message: q.Message})
	}
	return nil
}

func (c *Client) Enter(login, password string, register bool) (contracts.Profile, error) {
	creds := contracts.Credentials{Login: login, Password: password}
	var profile contracts.Profile
	if register {
		if err := c.Accounts().Register(&contracts.RegisterRequest{Credentials: creds}, &profile); err != nil {
			return contracts.Profile{}, err
		}
	}
	err := c.Accounts().Login(&contracts.LoginRequest{Credentials: creds}, &profile)
	return profile, err
}

func (c *Client) Resume(ticket string) (contracts.Profile, error) {
	var profile contracts.Profile
	err := c.Accounts().Resume(&contracts.ResumeRequest{Ticket: ticket}, &profile)
	return profile, err
}

func (c *Client) Logout(all bool) error {
	return c.Accounts().Logout(&contracts.LogoutRequest{All: all}, &contracts.Empty{})
}

func (c *Client) Post(body string) (Event, error) { return c.PostWithID(body, rand.Text()) }

func (c *Client) PostWithID(body, id string) (Event, error) {
	var out Event
	q := contracts.SendRequest{Text: contracts.Text{Body: body}, Operation: contracts.Operation{OperationID: id}}
	err := c.Chat().Send(&q, &out.Message)
	if err == nil && out.OperationID != id {
		return Event{}, errors.New("mismatched operation id")
	}
	return out, err
}

func (c *Client) Recipients() ([]contracts.OnlinePeer, error) {
	var out contracts.OnlinePeers
	err := c.Chat().Peers(&contracts.HistoryRequest{}, &out)
	return out.Peers, err
}

func (c *Client) peer(id string) (string, error) {
	peers, err := c.Recipients()
	if err != nil {
		return "", err
	}
	for _, p := range peers {
		if p.ID == id {
			return p.Name, nil
		}
	}
	return "", fmt.Errorf("unknown peer %q", id)
}

func (c *Client) Message(r rpc.Request, q *contracts.DirectRequest, ack *contracts.Operation) error {
	author, err := c.peer(r.PeerID)
	if err != nil {
		return err
	}
	c.receive(Event{Message: contracts.Message{OperationID: q.OperationID, Author: author, Body: q.Body}, Recipient: q.User()})
	*ack = q.Operation
	return nil
}

func (c *Client) SendDirect(ctx context.Context, id, body, op string) (Event, error) {
	recipient, err := c.peer(id)
	if err != nil {
		return Event{}, err
	}
	q := contracts.DirectRequest{Operation: contracts.Operation{OperationID: op}, Text: contracts.Text{Body: body}}
	var ack contracts.Operation
	_, err = c.Direct().Message(ctx, id, &q, &ack)
	if err == nil && ack != q.Operation {
		return Event{}, errors.New("mismatched peer operation")
	}
	return Event{Message: contracts.Message{OperationID: op, Author: q.User(), Body: body}, Recipient: recipient}, err
}
