package service

import (
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
)

func (s *Bookmarks) List(r rpc.Request, q *contracts.BookmarksListRequest, out *contracts.BookmarksListResponse) error {
	return s.access.withMember(r, "Bookmarks.List", func(owner string) error {
		items, err := s.saved.List(r, owner)
		if err != nil {
			return err
		}
		out.Items = make([]contracts.Bookmark, len(items))
		for i, m := range items {
			out.Items[i] = contracts.Bookmark(m)
		}
		return nil
	})
}
