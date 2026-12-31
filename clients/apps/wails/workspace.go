package desktop

import (
	"cmp"
	"slices"
	"sync"

	"github.com/v-grabko1999/seagull_example/clients/apps/wails/internal/client"
	"github.com/v-grabko1999/seagull_example/contracts"
)

// Workspace is the chat window snapshot. Revision orders snapshots, and
// recipient handles let the window address direct messages.
type Workspace struct {
	Revision     uint64
	Name, Notice string
	Messages     []Message
	Recipients   []Recipient
	Saved        []Bookmark
}

// Message is a display entry. Recipient is empty for a room message. CanSave
// is set only for a published room message.
type Message struct {
	ID                      int
	Author, Body, Recipient string
	Time                    int64
	Mine, CanSave           bool
}

// Bookmark is a saved room message displayed in the workspace.
type Bookmark struct {
	ID           int
	Author, Body string
	Time         int64
}

// Recipient is an online destination for a direct message. ID is the session handle.
type Recipient struct{ ID, Name string }

type windowState struct {
	mu         sync.Mutex
	generation uint64
	view       Workspace
}

func (w *windowState) snapshot() Workspace {
	w.mu.Lock()
	defer w.mu.Unlock()
	v := w.view
	v.Messages = slices.Clone(v.Messages)
	v.Recipients = slices.Clone(v.Recipients)
	v.Saved = slices.Clone(v.Saved)
	return v
}

func (w *windowState) begin(id uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.generation = id
	w.view = Workspace{Revision: w.view.Revision + 1, Messages: []Message{}, Recipients: []Recipient{}, Saved: []Bookmark{}}
}

// Ignore replies and callbacks for a closed window. Messages can arrive while
// Enter is fetching history. Keep them here until the initial view is ready.
func (w *windowState) change(id uint64, apply func(*Workspace)) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if id == 0 || id != w.generation {
		return false
	}
	apply(&w.view)
	w.view.Revision++
	return w.view.Name != ""
}
func (w *windowState) end(id uint64, notice string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if id != 0 && id != w.generation {
		return false
	}
	w.generation = 0
	w.view = Workspace{Revision: w.view.Revision + 1, Notice: notice}
	return true
}

func (v *Workspace) merge(m client.Message) {
	for _, old := range v.Messages {
		if old.ID == m.ID {
			return
		}
	}
	item := Message{ID: m.ID, Author: m.Author, Body: m.Body, Time: m.Time, Recipient: m.Recipient, Mine: m.Author == v.Name, CanSave: m.Recipient == "" && m.ID > 0}
	i, _ := slices.BinarySearchFunc(v.Messages, item, func(a, b Message) int {
		return cmp.Or(cmp.Compare(a.Time, b.Time), cmp.Compare(a.ID, b.ID))
	})
	v.Messages = slices.Insert(v.Messages, i, item)
	if len(v.Messages) > 100 {
		v.Messages = slices.Delete(v.Messages, 0, len(v.Messages)-100)
	}
}

func (v *Workspace) open(room client.RoomState) {
	v.Name = room.Name
	for i := range v.Messages {
		v.Messages[i].Mine = v.Messages[i].Author == v.Name
	}
	for _, m := range room.History {
		v.merge(client.Message{Message: m})
	}
}

func (v *Workspace) directory(items []contracts.OnlinePeer) {
	v.Recipients = make([]Recipient, len(items))
	for i, p := range items {
		v.Recipients[i] = Recipient(p)
	}
}
func (v *Workspace) afterBookmarkEdit(items []contracts.Bookmark, readErr error) {
	if readErr != nil {
		v.Notice = "Bookmark changes were saved. The list is still out of date."
		return
	}
	v.bookmarks(items)
}

func (v *Workspace) bookmarks(items []contracts.Bookmark) {
	v.Notice = ""
	v.Saved = make([]Bookmark, len(items))
	for i, m := range items {
		v.Saved[i] = Bookmark(m)
	}
}
