package service

import (
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
)

func (s *Bookmarks) Remove(r rpc.Request, q *contracts.BookmarksRemoveRequest, out *contracts.BookmarksRemoveResponse) error {
	return s.access.withMember(r, "Bookmarks.Remove", func(owner string) error {
		return s.saved.Remove(r, owner, q.BookmarkID)
	})
}
