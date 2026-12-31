package contracts

// BookmarksListRequest lists the signed-in profile's saved room messages.
type BookmarksListRequest struct{ Member }

// Bookmark is a saved copy of a room message. ID identifies the bookmark,
// and Time is the original publication time in Unix milliseconds.
type Bookmark struct {
	ID           int
	Author, Body string
	Time         int64
}

// BookmarksListResponse contains the profile's saved messages.
type BookmarksListResponse struct{ Items []Bookmark }
