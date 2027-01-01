package service

import (
	"github.com/seagull-rpc/seagull-rpc/rpc"
	"github.com/seagull-rpc/seagull_example/contracts"
)

func (s *Bookmarks) Save(r rpc.Request, q *contracts.BookmarksSaveRequest, out *contracts.BookmarksSaveResponse) error {
	return s.access.withMember(r, "Bookmarks.Save", func(owner string) error {
		return s.saved.Save(r, owner, q.MessageID)
	})
}
