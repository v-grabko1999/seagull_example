package client

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"time"

	rpcclient "github.com/v-grabko1999/seagull-rpc/client"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
)

const (
	maxPendingDirect  = 32
	maxDirectReceipts = 1024
)

var (
	errDirectSession   = errors.New("The direct chat session has ended")
	errDirectUncertain = errors.New("Direct message delivery was not confirmed. You can manually resend the same text to the same recipient in this session.")
)

type directDraft struct{ peer, body string }
type directReceipt struct{ sender, operation string }

type directSession struct {
	session  *rpcclient.Session
	sendMu   sync.Mutex
	pending  map[directDraft]string
	inboxMu  sync.Mutex
	receipts map[directReceipt]string
}

func (c *Client) directFor(s *rpcclient.Session) (*directSession, error) {
	c.directMu.Lock()
	defer c.directMu.Unlock()
	if s == nil || s.Context().Err() != nil || c.conn.Session() != s {
		return nil, errDirectSession
	}
	if c.directState == nil || c.directState.session != s {
		state := &directSession{
			session:  s,
			pending:  make(map[directDraft]string),
			receipts: make(map[directReceipt]string),
		}
		c.directState = state
		context.AfterFunc(s.Context(), func() {
			c.directMu.Lock()
			defer c.directMu.Unlock()
			if c.directState == state {
				c.directState = nil
			}
		})
	}
	return c.directState, nil
}

func (c *Client) peerName(id string) (string, error) {
	var result contracts.OnlinePeers
	if err := c.Chat().Peers(&contracts.HistoryRequest{}, &result); err != nil {
		return "", err
	}
	for _, peer := range result.Peers {
		if peer.ID == id {
			return peer.Name, nil
		}
	}
	return "", errors.New("The recipient is no longer online")
}

type directInbox struct {
	client  *Client
	receive func(Message)
}

// Message accepts a direct message for the current session. A retry with the
// same sender, operation ID, and body returns the same acknowledgment.
func (i *directInbox) Message(r rpc.Request, q *contracts.DirectRequest, ack *contracts.Operation) error {
	s := i.client.conn.Session()
	if s == nil || r.Session.ID() != s.ID() || r.Err() != nil {
		return errDirectSession
	}
	d, err := i.client.directFor(s)
	if err != nil {
		return err
	}
	key := directReceipt{sender: r.PeerID, operation: q.OperationID}
	d.inboxMu.Lock()
	known, err := d.checkReceipt(key, q.Body)
	d.inboxMu.Unlock()
	if err != nil {
		return err
	}
	if known {
		*ack = q.Operation
		return nil
	}
	name, err := i.client.peerName(r.PeerID)
	if err != nil {
		return err
	}
	d.inboxMu.Lock()
	defer d.inboxMu.Unlock()
	if r.Err() != nil || s.Context().Err() != nil {
		return errDirectSession
	}
	known, err = d.checkReceipt(key, q.Body)
	if err != nil {
		return err
	}
	if !known {
		d.receipts[key] = q.Body
		i.receive(Message{Message: contracts.Message{ID: -int(i.client.directID.Add(1)), OperationID: q.OperationID, Author: name, Body: q.Body, Time: time.Now().UnixMilli()}, Recipient: q.User()})
	}
	*ack = q.Operation
	return nil
}

// checkReceipt is called with inboxMu held. Keep existing receipts until the
// session ends so an old retry can't show up as a new message.
func (d *directSession) checkReceipt(key directReceipt, body string) (bool, error) {
	if previous, ok := d.receipts[key]; ok {
		if previous != body {
			return false, &rpc.Error{Code: 409, Msg: "This direct message ID was already used with different text"}
		}
		return true, nil
	}
	if len(d.receipts) >= maxDirectReceipts {
		return false, &rpc.Error{Code: 429, Msg: "The recipient has reached the direct message limit for this session and needs to sign in again."}
	}
	return false, nil
}

func (c *Client) postDirect(id, body string) (Message, error) {
	d, err := c.directFor(c.conn.Session())
	if err != nil {
		return Message{}, err
	}
	draft := directDraft{peer: id, body: body}
	return d.send(draft, func(ctx context.Context, operation string) (Message, error) {
		name, err := c.peerName(id)
		if err != nil {
			return Message{}, err
		}
		return c.sendDirect(ctx, id, name, body, operation)
	})
}

func (d *directSession) send(draft directDraft, deliver func(context.Context, string) (Message, error)) (Message, error) {
	d.sendMu.Lock()
	defer d.sendMu.Unlock()
	if d.session.Context().Err() != nil {
		return Message{}, errDirectSession
	}
	operation, retry := d.pending[draft]
	if !retry {
		if len(d.pending) >= maxPendingDirect {
			return Message{}, errors.New("Too many unconfirmed direct messages. Retry one of them or sign in again.")
		}
		operation = rand.Text()
	}
	ctx, cancel := context.WithTimeout(d.session.Context(), 30*time.Second)
	defer cancel()
	m, err := deliver(ctx, operation)
	if d.session.Context().Err() != nil {
		return Message{}, errDirectSession
	}
	switch {
	case err == nil:
		delete(d.pending, draft)
	case errors.Is(err, errDirectUncertain):
		d.pending[draft] = operation
	}
	return m, err
}

func (c *Client) sendDirect(ctx context.Context, id, name, body, operation string) (Message, error) {
	q := contracts.DirectRequest{Operation: contracts.Operation{OperationID: operation}, Text: contracts.Text{Body: body}}
	var ack contracts.Operation
	_, err := c.Direct().Message(ctx, id, &q, &ack)
	if err != nil {
		var remote *rpc.Error
		var unsent interface{ NotSent() bool }
		if errors.As(err, &remote) || errors.As(err, &unsent) && unsent.NotSent() {
			return Message{}, err
		}
		return Message{}, fmt.Errorf("%w: %w", errDirectUncertain, err)
	}
	if ack != q.Operation {
		return Message{}, errDirectUncertain
	}
	return Message{Message: contracts.Message{ID: -int(c.directID.Add(1)), OperationID: q.OperationID, Author: q.User(), Body: q.Body, Time: time.Now().UnixMilli()}, Recipient: name}, nil
}
