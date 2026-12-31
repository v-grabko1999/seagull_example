// Package contracts contains request components shared by the Go client and server.
package contracts

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/v-grabko1999/seagull-rpc/rpc"
)

// Credentials contains the profile name and password supplied for sign-in or registration.
type Credentials struct{ Login, Password string }

var validName = regexp.MustCompile(`^[\p{L}\p{N}_-]{2,24}$`)

// Validate checks the profile name and password length. The password must
// contain at least eight runes and fit in 72 bytes.
func (c *Credentials) Validate() error {
	if !validName.MatchString(c.Login) {
		return rpc.Invalid("Login", "Name must contain 2 to 24 letters, digits, hyphens or underscores")
	}
	if utf8.RuneCountInString(c.Password) < 8 || len(c.Password) > 72 {
		return rpc.Invalid("Password", "Password must be at least 8 characters and at most 72 bytes")
	}
	return nil
}

// RegisterRequest creates a profile. Sign-in is a separate request.
type RegisterRequest struct {
	rpc.Public
	Credentials
}

// LoginRequest starts an authenticated session and requests a device ticket.
type LoginRequest struct {
	rpc.Public
	Credentials
}

// Profile contains the display name and any ticket issued for this device.
type Profile struct{ Name, Ticket string }

// Auth requires an authenticated session and supplies its display name to the request.
type Auth struct {
	rpc.Protected
	name string
}

// Middleware reads the authenticated display name from the current session.
func (a *Auth) Middleware(r rpc.Request) error {
	a.name = r.Session.Get("user")
	if a.name == "" {
		return errors.New("Sign in first")
	}
	return nil
}

// User returns the display name set by Middleware.
func (a *Auth) User() string { return a.name }

// Member requires a current room grant before the gateway selects an executor.
type Member struct{ Auth }

// Access checks the room grant for the current RPC request.
type Access interface {
	Authorized(rpc.Request) (bool, error)
}

type accessKey struct{}

// WithAccess binds the gateway's session authority to the connection.
// No authority or ticket travels to an executor.
func WithAccess(ctx context.Context, guard Access) context.Context {
	return context.WithValue(ctx, accessKey{}, guard)
}

// BeforeRoute verifies the room grant using the gateway's session authority.
func (*Member) BeforeRoute(r rpc.Request) error {
	s, ok := r.Value(accessKey{}).(Access)
	if !ok {
		return &rpc.Error{Code: 401, Msg: "Sign in first"}
	}
	allowed, err := s.Authorized(r)
	if err != nil {
		return err
	}
	if !allowed {
		return &rpc.Error{Code: 401, Msg: "Sign in first"}
	}
	return nil
}

// Text is the body of a room or direct message.
type Text struct{ Body string }

// Validate rejects blank messages and bodies longer than 1,000 runes.
func (t *Text) Validate() error {
	if strings.TrimSpace(t.Body) == "" || utf8.RuneCountInString(t.Body) > 1000 {
		return rpc.Invalid("Body", "Message must contain 1 to 1,000 characters")
	}
	return nil
}

// Prepare trims whitespace from both ends of the message body.
func (t *Text) Prepare() { t.Body = strings.TrimSpace(t.Body) }

// Operation carries the client-assigned ID for one publication. A retry uses
// the original ID and body.
type Operation struct{ OperationID string }

// Validate requires a nonblank operation ID of at most 80 bytes.
func (o *Operation) Validate() error {
	if strings.TrimSpace(o.OperationID) == "" || len(o.OperationID) > 80 {
		return rpc.Invalid("OperationID", "Invalid operation ID")
	}
	return nil
}

// SendRequest publishes a message to the shared room.
type SendRequest struct {
	Member
	Text
	Operation
}

// DeliveryObserver relates a future outbox notification to an admitted send.
type DeliveryObserver interface{ ObserveDelivery(rpc.Request, string) }

// BeforeRoute records the publication for delivery tracing after the generated
// admission check has verified Member.
func (q *SendRequest) BeforeRoute(r rpc.Request, s DeliveryObserver) error {
	s.ObserveDelivery(r, q.OperationID)
	return nil
}

// HistoryRequest supplies the room membership required to read history or list recipients.
type HistoryRequest struct{ Member }

// OnlinePeer identifies an online recipient by session handle and display name.
type OnlinePeer struct{ ID, Name string }

// OnlinePeers lists active recipient sessions other than the caller's.
type OnlinePeers struct{ Peers []OnlinePeer }

// Message is a published room message. Time records publication in Unix milliseconds.
type Message struct {
	ID                        int
	Author, Body, OperationID string
	Time                      int64
}

// History contains the recent shared-room messages available to the member.
type History struct{ Messages []Message }

// InboxRequest carries a published room message from the server to a client.
// Only the server may call Inbox. Clients use Direct to message a peer.
type InboxRequest struct {
	rpc.Public
	Message
}

// Empty acknowledges a call that has no result fields.
type Empty struct{}

// DirectRequest carries the text and operation ID of a message to one online recipient.
type DirectRequest struct {
	Auth
	Text
	Operation
}

// Inbox receives publications from the shared room.
type Inbox interface {
	Receive(rpc.Request, *InboxRequest, *Empty) error
}

// Direct receives a direct message and acknowledges its operation ID.
type Direct interface {
	Message(rpc.Request, *DirectRequest, *Operation) error
}
