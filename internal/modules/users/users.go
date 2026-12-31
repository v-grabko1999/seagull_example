package users

import (
	"context"
	"errors"
	"golang.org/x/crypto/bcrypt"
	"strings"
	"time"
)

type Profiles interface {
	CreateProfile(ctx context.Context, key, name string, hash []byte) (bool, error)
	FindProfile(ctx context.Context, key string) (string, []byte, bool, error)
	HasProfile(ctx context.Context, key string) (bool, error)
}
type Logins interface {
	CreateLogin(ctx context.Context, digest, key string, expires time.Time) error
	FindLogin(ctx context.Context, digest string) (string, time.Time, bool, error)
	RemoveLogin(ctx context.Context, digest string) error
	RemoveLogins(ctx context.Context, key string) error
}
type Grants interface {
	Activate(ctx context.Context, id, digest, name, sessionID string, expires, until time.Time) error
	Deactivate(ctx context.Context, id string) error
	Renew(ctx context.Context, ids []string, until time.Time) error
	Active(ctx context.Context, id, name string) (bool, error)
	Online(ctx context.Context, exceptSessionID string) ([]OnlinePeer, error)
}
type Store interface {
	Profiles
	Logins
	Grants
}
type Users struct{ db Store }

func New(db Store) *Users { return &Users{db: db} }

func (u *Users) Register(ctx context.Context, name, password string) error {
	// Keep password hashing outside the write transaction.
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	created, err := u.db.CreateProfile(ctx, strings.ToLower(name), name, hash)
	if err != nil {
		return err
	}
	if !created {
		return errors.New("Name is already taken")
	}
	return nil
}
func (u *Users) Authenticate(ctx context.Context, name, password string) (string, error) {
	display, hash, found, err := u.db.FindProfile(ctx, strings.ToLower(name))
	if err != nil {
		return "", err
	}
	if !found || bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil {
		return "", errors.New("Incorrect name or password")
	}
	return display, nil
}
func (u *Users) CanPost(ctx context.Context, name string) bool {
	ok, err := u.PostingAllowed(ctx, name)
	return err == nil && ok
}

// PostingAllowed keeps storage failures distinguishable from a missing account.
func (u *Users) PostingAllowed(ctx context.Context, name string) (bool, error) {
	if name == "" {
		return false, nil
	}
	return u.db.HasProfile(ctx, strings.ToLower(name))
}
