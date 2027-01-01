package service

import (
	"github.com/seagull-rpc/seagull-rpc/rpc"
	"github.com/seagull-rpc/seagull_example/internal/modules/bookmarks"
)

// Bookmark transactions are serialized with session revocation on the server.
type Bookmarks struct {
	rpc.ServerOnly
	access *sessionAccess
	saved  *bookmarks.Bookmarks
}

func newBookmarks(auth *sessionAccess, saved *bookmarks.Bookmarks) *Bookmarks {
	return &Bookmarks{access: auth, saved: saved}
}
