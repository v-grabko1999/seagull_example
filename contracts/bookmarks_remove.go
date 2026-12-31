package contracts

import "github.com/v-grabko1999/seagull-rpc/rpc"

// BookmarksRemoveRequest removes a saved message by bookmark ID.
type BookmarksRemoveRequest struct {
	Member
	BookmarkID int
}

// Validate rejects a missing or nonpositive bookmark ID.
func (q *BookmarksRemoveRequest) Validate() error {
	if q.BookmarkID <= 0 {
		return rpc.Invalid("BookmarkID", "Select a bookmark")
	}
	return nil
}

// BookmarksRemoveResponse acknowledges removal of the bookmark.
type BookmarksRemoveResponse struct{}
