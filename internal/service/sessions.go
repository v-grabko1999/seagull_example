package service

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"time"

	rpcframework "github.com/v-grabko1999/seagull-rpc"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/internal/modules/identity"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
)

// Each connection has its own replicated state. Only the gateway associates it
// with a durable grant. Neither the digest nor the bearer is replicated.
var errForbidden = errors.New("Access denied")

// A disconnected process can leave an in-flight request on another
// connection. A renewal never authorizes work beyond this finite interval.
const (
	memberRole  rpc.Role = "member"
	grantLease           = 4 * time.Second
	renewPeriod          = time.Second
)

type sessionAccess struct {
	logger              rpcframework.Logger
	watchers            sync.WaitGroup
	users               *users.Users
	profileID           func(context.Context, string) (string, error)
	mu                  sync.RWMutex
	active              map[string]*binding
	tickets             *identity.Identity
	closed, maintaining bool
	stop                chan struct{}
}

type binding struct {
	id string
	users.Login
	until    time.Time
	endpoint *rpc.Endpoint
	done     chan struct{}
}

func newSessionAccess(logger rpcframework.Logger, u *users.Users, profileID func(context.Context, string) (string, error)) *sessionAccess {
	return &sessionAccess{logger: logger, users: u, profileID: profileID, tickets: identity.New(u), active: map[string]*binding{}, stop: make(chan struct{})}
}

func (i *sessionAccess) attach(r rpc.Request, grant users.Login) error {
	userID, err := i.profileID(r, grant.Name)
	if err != nil {
		return err
	}
	if err := r.Session.SetOnce(r, "user", grant.Name); err != nil {
		return err
	}
	// Serialize final verification with revocation, outside the client ACK.
	id := r.Session.ID()
	entry := &binding{id: rand.Text(), Login: grant, endpoint: r.Endpoint, done: make(chan struct{})}
	// This handle is not a bearer and cannot be used to restore a login.
	// Check its association with the authenticated session again on writes.
	if err := r.Session.Set(r, "membership", entry.id); err != nil {
		go r.Endpoint.Close()
		return err
	}
	i.mu.Lock()
	if i.closed {
		i.mu.Unlock()
		go r.Endpoint.Close()
		return users.ErrExpired
	}
	entry.until = time.Now().Add(grantLease)
	err = i.users.Activate(r, entry.id, grant, id, entry.until)
	if err == nil {
		i.active[id] = entry
		if !i.maintaining {
			i.maintaining = true
			i.watchers.Go(i.renew)
		}
		i.watchers.Add(1)
	}
	i.mu.Unlock()
	if err != nil {
		go r.Endpoint.Close()
		return err
	}
	go func() {
		defer i.watchers.Done()
		timer := time.NewTimer(time.Until(grant.Expires))
		defer timer.Stop()
		select {
		case <-entry.done:
			return
		case <-r.Endpoint.Done():
		case <-timer.C:
		}
		i.mu.Lock()
		current := i.active[id] == entry
		if current {
			delete(i.active, id)
		}
		i.mu.Unlock()
		if current {
			i.disconnect(entry.id)
			r.Endpoint.Close()
		}
	}()
	if err := r.Session.SetIdentity(r, userID, memberRole); err != nil {
		go r.Endpoint.Close()
		return err
	}
	return nil
}

func (i *sessionAccess) disconnect(id string) {
	// DELETE is idempotent and only addresses this connection's random ID.
	// Keep the lease as the fail-closed bound even if SQLite is unavailable.
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		err := i.users.Deactivate(ctx, id)
		cancel()
		if err == nil {
			return
		}
		i.logger.WarnContext(ctx, "Could not end the disconnected session")
		select {
		case <-i.stop:
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (i *sessionAccess) renew() {
	ticker := time.NewTicker(renewPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-i.stop:
			return
		case <-ticker.C:
		}
		i.mu.RLock()
		until := time.Now().Add(grantLease)
		ids := make([]string, 0, len(i.active))
		bindings := make([]*binding, 0, len(i.active))
		for _, g := range i.active {
			select {
			case <-g.endpoint.Done():
				continue
			default:
			}
			ids = append(ids, g.id)
			bindings = append(bindings, g)
		}
		i.mu.RUnlock()
		if len(ids) == 0 {
			continue
		}
		ctx, cancel := context.WithDeadline(context.Background(), until)
		err := i.users.Renew(ctx, ids, until)
		cancel()
		if err != nil {
			i.logger.WarnContext(ctx, "Could not restore access to sessions", "count", len(ids))
			continue
		}
		i.mu.Lock()
		for _, g := range bindings {
			g.until = until
		}
		i.mu.Unlock()
	}
}
func (g *binding) live() bool {
	now := time.Now()
	return now.Before(g.Expires) && now.Before(g.until)
}

// The grant is registered before SetIdentity completes so concurrent
// revocations can find it. Admit callbacks and member RPCs only after the
// client has acknowledged the role and both replicas agree.
func (g *binding) matches(s *rpc.Session) bool {
	return s.GetRole() == memberRole && g.Name == s.Get("user") && g.id == s.Get("membership")
}

func (i *sessionAccess) signIn(r rpc.Request, name string) (string, error) {
	grant, secret, err := i.users.Issue(r, name)
	if err != nil {
		return "", err
	}
	if err := i.attach(r, grant); err != nil {
		_ = i.users.Forget(r, grant, false)
		return "", err
	}
	return secret, nil
}

func (i *sessionAccess) restore(r rpc.Request, ticket string) (string, error) {
	grant, err := i.tickets.Resolve(r, ticket)
	if err != nil {
		return "", err
	}
	return grant.Name, i.attach(r, grant)
}

func (i *sessionAccess) Valid(ep *rpc.Endpoint) bool { return i.Authenticated(ep.State()) }

func (i *sessionAccess) Authenticated(state *rpc.Session) bool {
	i.mu.RLock()
	grant, ok := i.active[state.ID()]
	live := ok && !i.closed && grant.live()
	i.mu.RUnlock()
	return live && grant.matches(state)
}

func (i *sessionAccess) Authorized(r rpc.Request) (bool, error) {
	if err := r.Err(); err != nil {
		return false, err
	}
	i.mu.RLock()
	grant, err := i.current(r)
	i.mu.RUnlock()
	return grant != nil, err
}

// Close follows transport shutdown, before the shared database is closed.
func (i *sessionAccess) Close() {
	i.mu.Lock()
	if !i.closed {
		i.closed = true
		close(i.stop)
	}
	endpoints := make([]*rpc.Endpoint, 0, len(i.active))
	for _, grant := range i.active {
		endpoints = append(endpoints, grant.endpoint)
	}
	i.mu.Unlock()
	for _, ep := range endpoints {
		ep.Close()
	}
	i.watchers.Wait()
}

// The caller holds mu for as long as the authorization must remain valid.
// A missing binding means unauthenticated. Check the context after reading
// the session because the deadline may have elapsed while waiting for a lock.
func (i *sessionAccess) current(r rpc.Request) (*binding, error) {
	g := i.active[r.Session.ID()]
	if i.closed || g == nil || g.endpoint != r.Endpoint || !r.SessionUnchanged() ||
		!g.live() || !g.matches(r.Session) {
		g = nil
	}
	if err := r.Err(); err != nil {
		return nil, err
	}
	return g, nil
}

// Keep the grant stable through a local transaction. The callback must not
// perform RPC or take the identity lock recursively.
func (i *sessionAccess) withMember(r rpc.Request, method string, fn func(string) error) error {
	i.mu.RLock()
	defer i.mu.RUnlock()
	grant, err := i.current(r)
	if err != nil {
		return err
	}
	if grant == nil || !r.Endpoint.Allows(method) {
		return errForbidden
	}
	return fn(grant.Name)
}

func (i *sessionAccess) signOut(r rpc.Request, all bool) error {
	return r.Session.ResetAfter(r, func() error {
		return i.revoke(r, all)
	})
}

func (i *sessionAccess) revoke(r rpc.Request, all bool) error {
	i.mu.Lock()
	grant, err := i.current(r)
	if err != nil {
		i.mu.Unlock()
		return err
	}
	if grant == nil || !r.Endpoint.Allows("Accounts.Logout") {
		i.mu.Unlock()
		return users.ErrExpired
	}
	if err := i.users.Forget(r, grant.Login, all); err != nil {
		i.mu.Unlock()
		return err
	}
	var closeList []*rpc.Endpoint
	for id, g := range i.active {
		if g.Digest == grant.Digest || all && grant.Name == g.Name {
			delete(i.active, id)
			close(g.done)
			ep := g.endpoint
			if ep != r.Endpoint {
				closeList = append(closeList, ep)
			}
		}
	}
	i.mu.Unlock()
	for _, ep := range closeList {
		ep.Close()
	}
	return nil
}
