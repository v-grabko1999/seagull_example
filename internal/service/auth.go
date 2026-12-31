package service

import (
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
)

// Auth is an ordinary local dependency. The claim is an opaque, non-resumable
// handle issued by the gateway. Neither its bearer nor its digest is copied.
type Auth interface {
	Check(rpc.Request) (Actor, error)
}
type Actor struct{ Name, Grant string }
type postPolicy struct{ users *users.Users }

func NewAuth(u *users.Users) *postPolicy { return &postPolicy{u} }

func (a *postPolicy) Check(r rpc.Request) (Actor, error) {
	actor := Actor{Name: r.Session.Get("user"), Grant: r.Session.Get("membership")}
	if !r.SessionUnchanged() || actor.Name == "" || actor.Grant == "" {
		return Actor{}, &rpc.Error{Code: 401, Msg: "Authorization has expired"}
	}
	ok, err := a.users.Active(r, actor.Grant, actor.Name)
	if err != nil {
		return Actor{}, err
	}
	if !ok {
		return Actor{}, &rpc.Error{Code: 403, Msg: "Room access has been revoked"}
	}
	return actor, nil
}
