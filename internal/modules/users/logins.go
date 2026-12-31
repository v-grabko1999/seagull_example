package users

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

const Lifetime = 30 * 24 * time.Hour

var ErrExpired = errors.New("Authorization is invalid. Sign in again.")

type Login struct {
	Digest, Name string
	Expires      time.Time
}

func Digest(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func (u *Users) Issue(ctx context.Context, name string) (Login, string, error) {
	secret := rand.Text()
	login := Login{Digest: Digest(secret), Name: name, Expires: time.Now().Add(Lifetime).Truncate(time.Second)}
	err := u.db.CreateLogin(ctx, login.Digest, strings.ToLower(name), login.Expires)
	return login, secret, err
}
func (u *Users) Lookup(ctx context.Context, digest string) (Login, error) {
	name, expires, found, err := u.db.FindLogin(ctx, digest)
	if err != nil {
		return Login{}, err
	}
	if !found {
		return Login{}, ErrExpired
	}
	return Login{digest, name, expires}, nil
}
func (u *Users) Forget(ctx context.Context, login Login, all bool) error {
	if all {
		return u.db.RemoveLogins(ctx, strings.ToLower(login.Name))
	}
	return u.db.RemoveLogin(ctx, login.Digest)
}

// Activate binds an opaque session grant to an existing, unexpired login.
func (u *Users) Activate(ctx context.Context, id string, grant Login, sessionID string, until time.Time) error {
	return u.db.Activate(ctx, id, grant.Digest, grant.Name, sessionID, grant.Expires, until)
}
func (u *Users) Renew(ctx context.Context, ids []string, until time.Time) error {
	return u.db.Renew(ctx, ids, until)
}
func (u *Users) Deactivate(ctx context.Context, id string) error { return u.db.Deactivate(ctx, id) }
func (u *Users) Active(ctx context.Context, id, name string) (bool, error) {
	return u.db.Active(ctx, id, name)
}

// OnlinePeer contains only public session information.
type OnlinePeer struct{ ID, Name string }

func (u *Users) Online(ctx context.Context, exceptSessionID string) ([]OnlinePeer, error) {
	return u.db.Online(ctx, exceptSessionID)
}
