package client

import (
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/v-grabko1999/seagull_example/contracts"
)

// RoomState contains what a new window needs after signing in.
type RoomState struct {
	Name    string
	Ticket  string
	History []contracts.Message
}

// Enter optionally creates a profile, signs in, and loads the shared-room history.
func (c *Client) Enter(login, password string, register bool) (RoomState, error) {
	credentials := contracts.Credentials{Login: strings.TrimSpace(login), Password: password}
	var profile contracts.Profile
	if register {
		if err := c.Accounts().Register(&contracts.RegisterRequest{Credentials: credentials}, &profile); err != nil {
			return RoomState{}, err
		}
	}
	if err := c.Accounts().Login(&contracts.LoginRequest{Credentials: credentials}, &profile); err != nil {
		return RoomState{}, err
	}
	return c.load(profile)
}

// Resume signs in with a device ticket and loads the shared-room history.
func (c *Client) Resume(ticket string) (RoomState, error) {
	var profile contracts.Profile
	if err := c.Accounts().Resume(&contracts.ResumeRequest{Ticket: ticket}, &profile); err != nil {
		return RoomState{}, err
	}
	return c.load(profile)
}

// Logout requests revocation of the current device ticket or all profile tickets.
func (c *Client) Logout(all bool) error {
	return c.Accounts().Logout(&contracts.LogoutRequest{All: all}, &contracts.Empty{})
}
func (c *Client) load(profile contracts.Profile) (RoomState, error) {
	var h contracts.History
	if err := c.Chat().History(&contracts.HistoryRequest{}, &h); err != nil {
		return RoomState{}, fmt.Errorf("load room history: %w", err)
	}
	return RoomState{Name: profile.Name, Ticket: profile.Ticket, History: h.Messages}, nil
}

// Recipients lists other online sessions available for direct messages.
func (c *Client) Recipients() ([]contracts.OnlinePeer, error) {
	var out contracts.OnlinePeers
	err := c.Chat().Peers(&contracts.HistoryRequest{}, &out)
	return out.Peers, err
}

// Preserve the operation across retries of an unacknowledged room message.
type outbox struct {
	sync.Mutex
	body      string
	operation contracts.Operation
}

// Pending is an unacknowledged room publication, retained only in memory.
type Pending struct {
	Body      string
	Operation contracts.Operation
}

// Pending returns the current unacknowledged room publication, if any.
func (c *Client) Pending() Pending {
	c.pending.Lock()
	defer c.pending.Unlock()
	return Pending{Body: c.pending.body, Operation: c.pending.operation}
}

// SetPending restores the in-memory retry state for a room publication.
func (c *Client) SetPending(p Pending) {
	c.pending.Lock()
	defer c.pending.Unlock()
	c.pending.body, c.pending.operation = p.Body, p.Operation
}

// Post sends a room publication or a direct message. A room publication
// keeps its operation ID until an acknowledgment or a change to the body.
func (c *Client) Post(recipient, body string) (Message, error) {
	if recipient != "" {
		return c.postDirect(recipient, body)
	}
	p := &c.pending
	p.Lock()
	defer p.Unlock()
	if p.body != body || p.operation.OperationID == "" {
		p.body = body
		p.operation = contracts.Operation{OperationID: rand.Text()}
	}
	q := contracts.SendRequest{Text: contracts.Text{Body: body}, Operation: p.operation}
	var out contracts.Message
	if err := c.Chat().Send(&q, &out); err != nil {
		return Message{}, err
	}
	if out.OperationID != p.operation.OperationID {
		return Message{}, errors.New("The acknowledgment does not match the operation")
	}
	p.operation = contracts.Operation{}
	p.body = ""
	return Message{Message: out}, nil
}
