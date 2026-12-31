package dbsql

import (
	"context"
	"github.com/v-grabko1999/seagull_example/internal/modules/bookmarks"
	sqlgen "github.com/v-grabko1999/seagull_example/internal/storages/db_sql/sqlgen"
)

type Bookmarks struct{ q *sqlgen.Queries }

func (b Bookmarks) Save(ctx context.Context, owner, operation string, m bookmarks.Bookmark) error {
	return b.q.SaveBookmark(ctx, sqlgen.SaveBookmarkParams{Owner: owner, Author: m.Author, OperationID: operation, Body: m.Body, SentAt: m.Time})
}

func (b Bookmarks) Remove(ctx context.Context, owner string, id int) error {
	return b.q.RemoveBookmark(ctx, sqlgen.RemoveBookmarkParams{Owner: owner, ID: int64(id)})
}

func (b Bookmarks) List(ctx context.Context, owner string) ([]bookmarks.Bookmark, error) {
	rows, err := b.q.ListBookmarks(ctx, owner)
	if err != nil {
		return nil, err
	}
	out := make([]bookmarks.Bookmark, len(rows))
	for i, m := range rows {
		out[i] = bookmarks.Bookmark{ID: int(m.ID), Author: m.Author, Body: m.Body, Time: m.SentAt}
	}
	return out, nil
}
