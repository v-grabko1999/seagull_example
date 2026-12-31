package client

import "github.com/v-grabko1999/seagull_example/contracts"

// SaveMessage bookmarks a room message by its history ID.
func (c *Client) SaveMessage(id int) error {
	return c.Bookmarks().Save(&contracts.BookmarksSaveRequest{MessageID: id}, &contracts.BookmarksSaveResponse{})
}

// RemoveBookmark removes a saved item by its bookmark ID.
func (c *Client) RemoveBookmark(id int) error {
	return c.Bookmarks().Remove(&contracts.BookmarksRemoveRequest{BookmarkID: id}, &contracts.BookmarksRemoveResponse{})
}

// SavedMessages lists bookmarks for the signed-in profile.
func (c *Client) SavedMessages() ([]contracts.Bookmark, error) {
	var out contracts.BookmarksListResponse
	err := c.Bookmarks().List(&contracts.BookmarksListRequest{}, &out)
	return out.Items, err
}
