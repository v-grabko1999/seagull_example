// Package service connects the contracts to the local modules.
package service

import (
	"context"
	"errors"

	seagull "github.com/v-grabko1999/seagull-rpc"
	"github.com/v-grabko1999/seagull-rpc/cluster"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/internal/modules/room"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
)

//go:generate go tool seagull generate

const ApplicationVersion = "seagull-chat/3"

// Each empty marker can be embedded in multiple services. The matching
// rpc.NewNode declarations live in nodes.go.
type ChatNode struct{}
type VideoNode struct{}
type AV struct{}

type routeByUser struct{}

// RouteByUser selects per-author affinity for the concurrent load test.
// This owner-only option isn't taken from an untrusted request.
func RouteByUser(ctx context.Context) context.Context {
	return context.WithValue(ctx, routeByUser{}, true)
}

func ChatPlacement() (cluster.Access, cluster.Router) {
	return cluster.Access{Read: []string{"user", "membership"}}, func(r rpc.Request, _ string, _ any) string {
		if r.Value(routeByUser{}) == true {
			return r.Session.Get("user")
		}
		return "public-room"
	}
}

type Chat struct {
	delivery deliveryOrigins
	ChatNode
	AV
	room      *room.Room
	auth      Auth
	users     *users.Users
	telemetry seagull.Telemetry
	logger    seagull.Logger
}

func NewChat(data *room.Room, auth Auth, u *users.Users, telemetry seagull.Telemetry, logger seagull.Logger) *Chat {
	return &Chat{room: data, auth: auth, users: u, telemetry: telemetry, logger: logger}
}

func (s *Chat) Send(r rpc.Request, q *contracts.SendRequest, out *contracts.Message) error {
	actor, err := s.auth.Check(r)
	if err != nil {
		return err
	}
	if actor.Name != q.User() {
		return &rpc.Error{Code: 401, Msg: "The signed-in user changed"}
	}
	ctx, span := s.telemetry.Start(r, "room.Add")
	defer span.End()
	msg, created, err := s.room.Add(ctx, actor.Grant, actor.Name, q.OperationID, q.Body)
	if err != nil {
		span.Error(err)
	}
	if errors.Is(err, room.ErrInactiveGrant) {
		return &rpc.Error{Code: 403, Msg: err.Error()}
	}
	if errors.Is(err, room.ErrBusy) {
		return &rpc.Error{Code: 503, Msg: "The store is busy. Retry with the same OperationID."}
	}
	if errors.Is(err, room.ErrOperationConflict) {
		return &rpc.Error{Code: 409, Msg: err.Error()}
	}
	if err != nil {
		return err
	}
	*out = contracts.Message(msg)
	if created {
		s.telemetry.Counter("messages.sent").Add(ctx, 1)
		s.logger.InfoContext(ctx, "chat message stored")
	}
	return nil
}

func (s *Chat) History(r rpc.Request, _ *contracts.HistoryRequest, out *contracts.History) error {
	if _, err := s.auth.Check(r); err != nil {
		return err
	}
	messages, err := s.room.History(r)
	if err != nil {
		return err
	}
	out.Messages = make([]contracts.Message, len(messages))
	for i, m := range messages {
		out.Messages[i] = contracts.Message(m)
	}
	return nil
}
func (s *Chat) Peers(r rpc.Request, _ *contracts.HistoryRequest, out *contracts.OnlinePeers) error {
	if _, err := s.auth.Check(r); err != nil {
		return err
	}
	list, err := s.users.Online(r, r.Caller().ID)
	if err != nil {
		return err
	}
	out.Peers = make([]contracts.OnlinePeer, len(list))
	for i, p := range list {
		out.Peers[i] = contracts.OnlinePeer(p)
	}
	return nil
}
