// Package bookmarks keeps private copies of public room messages.
package bookmarks

import (
	"context"
	"errors"
	"strings"

	"github.com/v-grabko1999/seagull_example/internal/modules/room"
)

type Bookmark struct {
	ID           int
	Author, Body string
	Time         int64
}
type Store interface {
	SaveBookmark(ctx context.Context, owner, operation string, m Bookmark) error
	RemoveBookmark(ctx context.Context, owner string, id int) error
	ListBookmarks(ctx context.Context, owner string) ([]Bookmark, error)
}

type Bookmarks struct {
	db   Store
	room *room.Room
}

func New(db Store, r *room.Room) *Bookmarks {
	return &Bookmarks{db: db, room: r}
}

func (b *Bookmarks) Save(ctx context.Context, owner string, id int) error {
	// The client may only select a public message. Author and body come from the room.
	history, err := b.room.History(ctx)
	if err != nil {
		return err
	}
	for _, m := range history {
		if m.ID == id {
			return b.db.SaveBookmark(ctx, strings.ToLower(owner), m.OperationID, Bookmark{Author: m.Author, Body: m.Body, Time: m.Time})
		}
	}
	return errors.New("This message is no longer in the room history")
}
func (b *Bookmarks) Remove(ctx context.Context, owner string, id int) error {
	return b.db.RemoveBookmark(ctx, strings.ToLower(owner), id)
}
func (b *Bookmarks) List(ctx context.Context, owner string) ([]Bookmark, error) {
	return b.db.ListBookmarks(ctx, strings.ToLower(owner))
}
