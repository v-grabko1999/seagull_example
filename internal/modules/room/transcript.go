package room

import (
	"context"
	"encoding/json"
	"io"
	"time"
)

// WriteTranscript snapshots the room before doing I/O. Operation IDs stay private.
func (r *Room) WriteTranscript(ctx context.Context, w io.Writer) (int, error) {
	history, err := r.History(ctx)
	if err != nil {
		return 0, err
	}
	return WriteTranscript(w, history)
}

func WriteTranscript(w io.Writer, history []Message) (int, error) {
	type line struct {
		Time   time.Time `json:"time"`
		Author string    `json:"author"`
		Body   string    `json:"body"`
	}

	enc := json.NewEncoder(w)
	for n, m := range history {
		if err := enc.Encode(line{time.UnixMilli(m.Time).UTC(), m.Author, m.Body}); err != nil {
			return n, err
		}
	}
	return len(history), nil
}
