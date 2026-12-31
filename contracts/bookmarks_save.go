package contracts

import "github.com/v-grabko1999/seagull-rpc/rpc"

// BookmarksSaveRequest saves a room message by its history ID. The server
// supplies the author and body from the stored message.
type BookmarksSaveRequest struct {
	Member
	MessageID int
}

// Validate rejects a missing or nonpositive message ID.
func (q *BookmarksSaveRequest) Validate() error {
	if q.MessageID <= 0 {
		return rpc.Invalid("MessageID", "Select a message from the public room")
	}
	return nil
}

// BookmarksSaveResponse acknowledges that the message is saved.
type BookmarksSaveResponse struct{}
