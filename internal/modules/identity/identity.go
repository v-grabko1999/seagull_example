// Package identity exchanges durable credentials for short-lived, one-use
// tickets. It owns no network sessions and has no transport dependencies.
package identity

import (
	"context"
	"crypto/rand"
	"strings"
	"sync"
	"time"

	"github.com/v-grabko1999/seagull_example/internal/modules/users"
)

type Logins interface {
	Lookup(context.Context, string) (users.Login, error)
}

type Identity struct {
	logins Logins
	codes  sync.Map
}

func New(logins Logins) *Identity { return &Identity{logins: logins} }

const lifetime = time.Minute

type exchange struct {
	digest  string
	expires time.Time
}

func (i *Identity) Expiry(ctx context.Context, secret string) (time.Time, error) {
	grant, err := i.logins.Lookup(ctx, users.Digest(secret))
	return grant.Expires, err
}

func (i *Identity) Exchange(ctx context.Context, secret string) (string, error) {
	grant, err := i.logins.Lookup(ctx, users.Digest(secret))
	if err != nil {
		return "", err
	}
	ticket := "web." + rand.Text()
	i.codes.Store(ticket, exchange{grant.Digest, time.Now().Add(lifetime)})
	time.AfterFunc(lifetime, func() { i.codes.Delete(ticket) })
	return ticket, nil
}

// Resolve consumes a ticket atomically. Always recheck the durable login, even
// when the short-lived ticket itself hasn't expired yet.
func (i *Identity) Resolve(ctx context.Context, ticket string) (users.Login, error) {
	var digest string
	if strings.HasPrefix(ticket, "web.") {
		v, ok := i.codes.LoadAndDelete(ticket)
		if !ok || !time.Now().Before(v.(exchange).expires) {
			return users.Login{}, users.ErrExpired
		}
		digest = v.(exchange).digest
	} else {
		digest = users.Digest(ticket)
	}
	return i.logins.Lookup(ctx, digest)
}
