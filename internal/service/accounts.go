package service

import (
	"context"
	"errors"
	"time"

	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
)

type Accounts struct {
	rpc.ServerOnly
	users  *users.Users
	access *sessionAccess
}

func newAccounts(u *users.Users, auth *sessionAccess) *Accounts {
	return &Accounts{users: u, access: auth}
}

func (s *Accounts) Register(r rpc.Request, q *contracts.RegisterRequest, out *contracts.Profile) error {
	if err := s.users.Register(r, q.Login, q.Password); err != nil {
		return err
	}
	out.Name = q.Login
	return nil
}
func (s *Accounts) Login(r rpc.Request, q *contracts.LoginRequest, out *contracts.Profile) error {
	name, err := s.users.Authenticate(r, q.Login, q.Password)
	if err != nil {
		return err
	}
	token, err := s.access.signIn(r, name)
	if err != nil {
		return err
	}
	out.Name, out.Ticket = name, token
	return nil
}
func (s *Accounts) Resume(r rpc.Request, q *contracts.ResumeRequest, out *contracts.Profile) error {
	name, err := s.access.restore(r, q.Ticket)
	if errors.Is(err, users.ErrExpired) {
		return &rpc.Error{Code: 401, Msg: err.Error()}
	}
	out.Name = name
	return err
}
func (s *Accounts) Logout(r rpc.Request, q *contracts.LogoutRequest, _ *contracts.Empty) error {
	return s.access.signOut(r, q.All)
}

func (s *Accounts) Authorized(r rpc.Request) (bool, error) {
	return s.access.Authorized(r)
}
func (s *Accounts) Valid(ep *rpc.Endpoint) bool           { return s.access.Valid(ep) }
func (s *Accounts) Authenticated(state *rpc.Session) bool { return s.access.Authenticated(state) }

// DeviceExpiry and DeviceTicket are local operations for the HTTP adapter.
func (s *Accounts) DeviceExpiry(ctx context.Context, secret string) (time.Time, error) {
	return s.access.tickets.Expiry(ctx, secret)
}

// An expired device has no ticket. Keep transient failures distinct so the
// adapter does not discard a credential on a storage outage.
func (s *Accounts) DeviceTicket(ctx context.Context, secret string) (string, error) {
	code, err := s.access.tickets.Exchange(ctx, secret)
	if errors.Is(err, users.ErrExpired) {
		return "", nil
	}
	return code, err
}
