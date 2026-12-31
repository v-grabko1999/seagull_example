package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	rpcframework "github.com/v-grabko1999/seagull-rpc"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
)

func currentGrant(ctx context.Context) (*sessionAccess, rpc.Request, *binding) {
	return grantWithRole(ctx, "member")
}

func grantWithRole(ctx context.Context, role rpc.Role) (*sessionAccess, rpc.Request, *binding) {
	auth := newSessionAccess(rpcframework.ServiceLogger(ctx, "Accounts"), nil, nil)
	req := rpc.Request{Context: ctx, Endpoint: &rpc.Endpoint{}}
	req = req.WithOrigin(rpc.Origin{
		Role: role, Caller: rpc.EndpointMeta{ID: "one"},
		Values: map[string]string{"user": "member", "membership": "grant"},
	}, func(context.Context, string, string, bool) error { return nil })
	g := &binding{id: "grant", until: time.Now().Add(time.Minute), Login: users.Login{Name: "member", Expires: time.Now().Add(time.Hour)}, endpoint: req.Endpoint}
	auth.active["one"] = g
	return auth, req, g
}

// The grant and the replicated membership already exist while SetIdentity
// is waiting for the receiver to confirm its role. No callback or member
// operation may be admitted in this window.
func TestAccessWaitsForConfirmedIdentity(t *testing.T) {
	for _, role := range []rpc.Role{"guest", "member"} {
		t.Run(string(role), func(t *testing.T) {
			auth, r, _ := grantWithRole(t.Context(), role)
			want := role == "member"
			if auth.Authenticated(r.Session.ReadOnly()) != want {
				t.Errorf("broadcast admission for role %q should be %v", role, want)
			}
			if ok, err := auth.Authorized(r); err != nil || ok != want {
				t.Errorf("RPC admission for role %q = %v, %v, want %v", role, ok, err, want)
			}
		})
	}
}

func TestCurrentGrantAndRevision(t *testing.T) {
	auth, r, grant := currentGrant(t.Context())
	confirm := func(want bool) {
		t.Helper()
		if ok, err := auth.Authorized(r); err != nil || ok != want {
			t.Fatal("grant", ok, err)
		}
		called := false
		err := auth.withMember(r, "Bookmarks.Save", func(name string) error {
			called = true
			if name != "member" {
				t.Fatal(name)
			}
			return nil
		})
		if called != want || (err == nil) != want {
			t.Fatal("storage grant", called, err)
		}
	}
	confirm(true)
	grant.Expires = time.Now().Add(-time.Second)
	confirm(false)
	grant.Expires = time.Now().Add(time.Hour)
	other := r.Endpoint
	r.Endpoint = &rpc.Endpoint{}
	confirm(false)
	r.Endpoint = other
	if err := r.Session.Set(t.Context(), "user", ""); err != nil {
		t.Fatal(err)
	}
	if err := r.Session.Set(t.Context(), "user", "member"); err != nil {
		t.Fatal(err)
	}
	confirm(false)
}

// Signal when admission has checked a live context, before it tries to read
// the grant. A concurrent login/logout can hold the session lock beyond the
// caller's budget. This must not turn cancellation into failed authentication.
type observedContext struct {
	context.Context
	once    sync.Once
	checked chan error
}

func (c *observedContext) Err() error {
	err := c.Context.Err()
	c.once.Do(func() { c.checked <- err })
	return err
}

func TestAdmissionCanceledWhileWaitingForGrant(t *testing.T) {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		t.Run(cause.Error(), func(t *testing.T) {
			auth, r, _ := currentGrant(t.Context())
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if cause == context.DeadlineExceeded {
				var stop context.CancelFunc
				ctx, stop = context.WithTimeout(ctx, 50*time.Millisecond)
				defer stop()
			}
			probe := &observedContext{Context: ctx, checked: make(chan error, 1)}
			r.Context = contracts.WithAccess(probe, auth)
			result := make(chan error, 1)
			auth.mu.Lock()
			go func() { result <- new(contracts.Member).BeforeRoute(r) }()
			select {
			case first := <-probe.checked:
				if first != nil {
					auth.mu.Unlock()
					t.Fatal("context expired before entering admission", first)
				}
			case <-time.After(3 * time.Second):
				auth.mu.Unlock()
				t.Fatal("admission did not check context before taking the lock")
			}
			if cause == context.Canceled {
				cancel()
			}
			<-ctx.Done()
			auth.mu.Unlock()
			if err := <-result; !errors.Is(err, cause) {
				t.Fatalf("admission returned %T %v, want %v", err, err, cause)
			}
			r.Context = contracts.WithAccess(t.Context(), auth)
			if err := new(contracts.Member).BeforeRoute(r); err != nil {
				t.Fatal("canceled attempt invalidated live grant", err)
			}
		})
	}
}

func TestCanceledMemberDoesNotTouchStorage(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	auth, r, _ := currentGrant(ctx)
	cancel()
	if err := auth.withMember(r, "Bookmarks.Save", func(string) error {
		t.Fatal("storage operation after cancellation")
		return nil
	}); !errors.Is(err, context.Canceled) {
		t.Errorf("withMember returned %v", err)
	}
	if err := auth.signOut(r, false); !errors.Is(err, context.Canceled) {
		t.Errorf("signOut returned %v", err)
	}
	if len(auth.active) != 1 {
		t.Fatal("canceled logout revoked the session")
	}
}

func BenchmarkLocalAuthorization(b *testing.B) {
	auth, r, _ := currentGrant(b.Context())
	b.ReportAllocs()
	for b.Loop() {
		if ok, err := auth.Authorized(r); !ok || err != nil {
			b.Fatal(ok, err)
		}
	}
}
