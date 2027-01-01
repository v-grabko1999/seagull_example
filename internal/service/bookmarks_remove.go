package service

import (
	"github.com/seagull-rpc/seagull-rpc/rpc"
	"github.com/seagull-rpc/seagull_example/contracts"
)

func (s *Bookmarks) Remove(r rpc.Request, q *contracts.BookmarksRemoveRequest, out *contracts.BookmarksRemoveResponse) error {
	return s.access.withMember(r, "Bookmarks.Remove", func(owner string) error {
		return s.saved.Remove(r, owner, q.BookmarkID)
	})
}
