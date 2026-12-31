package room

import (
	"context"
	"errors"
)

var (
	ErrBusy              = errors.New("room temporarily busy")
	ErrInactiveGrant     = errors.New("Authorization is invalid. Sign in again.")
	ErrOperationConflict = errors.New("The operation ID was already used with different text")
)

type Message struct {
	ID                        int
	Author, Body, OperationID string
	Time                      int64
}

// CheckReplay is applied to the immutable first write inside the transaction.
func (m Message) CheckReplay(body string) error {
	if m.Body != body {
		return ErrOperationConflict
	}
	return nil
}

type Store interface {
	// AddMessage must check the current grant, resolve the author's operation
	// ID (including CheckReplay), and append in one atomic operation.
	AddMessage(ctx context.Context, grantID, author, operation, body string) (Message, bool, error)
	RoomMessages(ctx context.Context, after, limit int, history bool) ([]Message, error)
	LastMessageID(context.Context) (int, error)
}
type Room struct{ db Store }

func New(db Store) *Room { return &Room{db: db} }
func (r *Room) Add(ctx context.Context, grantID, author, operation, body string) (Message, bool, error) {
	return r.db.AddMessage(ctx, grantID, author, operation, body)
}
func (r *Room) History(ctx context.Context) ([]Message, error) {
	return r.db.RoomMessages(ctx, 0, 100, true)
}
func (r *Room) Since(ctx context.Context, after, limit int) ([]Message, error) {
	return r.db.RoomMessages(ctx, after, limit, false)
}
func (r *Room) LastID(ctx context.Context) (int, error) { return r.db.LastMessageID(ctx) }
