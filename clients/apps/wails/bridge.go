// Package desktop manages chat, playback, and the connection for a Wails window.
package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	rpcclient "github.com/v-grabko1999/seagull-rpc/client"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull-rpc/wails"
	"github.com/v-grabko1999/seagull_example/clients/apps/wails/internal/client"
)

// Bridge exposes chat and playback actions to one Wails window. It serializes
// window actions while allowing incoming events to update the view during an RPC.
type Bridge struct {
	actions     sync.Mutex
	video       *playback
	link        wails.Bridge[*client.Client]
	id          uint64
	state       windowState
	server      client.Server
	device      string
	retry       *time.Timer
	emit        func(string, any)
	pending     client.Pending
	pendingUser string
}

// View returns a snapshot of the current workspace.
func (b *Bridge) View() Workspace { return b.state.snapshot() }
func (b *Bridge) notify()         { b.emit("workspace", b.View()) }
func (b *Bridge) update(id uint64, apply func(*Workspace)) {
	if b.state.change(id, apply) {
		b.notify()
	}
}

// Enter signs in and loads the initial workspace. If register is true, it
// first creates the profile. An open workspace must be signed out first.
func (b *Bridge) Enter(login, password string, register bool) error {
	b.actions.Lock()
	defer b.actions.Unlock()
	b.cancelRetry()
	return b.open(login, password, register, "")
}

func (b *Bridge) cancelRetry() {
	if b.retry != nil {
		b.retry.Stop()
		b.retry = nil
	}
}
func (b *Bridge) schedule() {
	if b.device == "" {
		return
	}
	b.cancelRetry()
	var timer *time.Timer
	timer = time.AfterFunc(3*time.Second, func() {
		b.actions.Lock()
		defer b.actions.Unlock()
		if b.retry == timer {
			_ = b.restore()
		}
	})
	b.retry = timer
}

// Restore returns the current workspace, trying a saved device ticket if
// signed out. On RPC error 401, Restore removes the ticket and reports any
// removal error. Other sign-in errors schedule a retry and are returned to
// the caller.
func (b *Bridge) Restore() (Workspace, error) {
	b.actions.Lock()
	defer b.actions.Unlock()
	if err := b.restore(); err != nil {
		return Workspace{}, err
	}
	return b.View(), nil
}
func (b *Bridge) restore() error {
	b.cancelRetry()
	if b.device == "" || b.View().Name != "" {
		return nil
	}
	token, err := os.ReadFile(b.device)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	err = b.open("", "", false, string(token))
	var remote *rpc.Error
	if errors.As(err, &remote) && remote.Code == 401 {
		return b.remember("")
	}
	if err != nil {
		b.schedule()
	}
	return err
}

func (b *Bridge) open(login, password string, register bool, ticket string) error {
	if b.View().Name != "" {
		return errors.New("Sign out of the current profile first")
	}
	id, err := b.link.Connect(func(id uint64) (*client.Client, error) {
		b.state.begin(id)
		c, err := b.server.Dial(func(m client.Message) {
			b.update(id, func(v *Workspace) { v.merge(m) })
		})
		if err != nil {
			return nil, err
		}
		var room client.RoomState
		if ticket != "" {
			room, err = c.Resume(ticket)
		} else {
			room, err = c.Enter(login, password, register)
		}
		if err != nil {
			c.Close()
			return nil, err
		}
		peers, err := c.Recipients()
		if err != nil {
			c.Close()
			return nil, fmt.Errorf("load recipients: %w", err)
		}
		saved, err := c.SavedMessages()
		if err != nil {
			c.Close()
			return nil, fmt.Errorf("load saved messages: %w", err)
		}
		if room.Ticket != "" {
			if err := b.remember(room.Ticket); err != nil {
				_ = c.Logout(false)
				c.Close()
				return nil, err
			}
		}
		if b.pendingUser != room.Name {
			b.pending = client.Pending{}
			b.pendingUser = ""
		}
		b.state.change(id, func(v *Workspace) {
			v.directory(peers)
			v.bookmarks(saved)
			v.open(room)
		})
		return c, nil
	}, func(id uint64) {
		b.actions.Lock()
		defer b.actions.Unlock()
		if b.state.end(id, "Connection lost.") {
			b.stopVideo()
			b.schedule()
			b.notify()
		}
	})
	if err != nil {
		b.state.end(0, "")
		b.notify()
		return err
	}
	b.id = id
	b.notify()
	return nil
}

// Logout signs out this device. If all is true, it requests sign-out on every
// device. A timeout closes the local workspace and reports that the server did
// not confirm revocation.
func (b *Bridge) Logout(all bool) error {
	b.actions.Lock()
	defer b.actions.Unlock()
	c, err := b.link.Current()
	if err != nil {
		return err
	}
	return b.finishLogout(all, c.Logout(all))
}

// finishLogout is called with actions held.
func (b *Bridge) finishLogout(all bool, err error) error {
	var remote *rpc.Error
	switch {
	case err == nil:
	case errors.Is(err, rpcclient.ErrReconnect):
		// The old session ended. This window does not need a guest connection.
		if errors.As(err, &remote) {
			err = remote
		} else {
			err = nil
		}
	case errors.Is(err, context.DeadlineExceeded):
		scope := "sign-out"
		if all {
			scope = "sign-out on all devices"
		}
		err = fmt.Errorf("signed out of this window. The server did not confirm %s: %w", scope, err)
	default:
		return err
	}
	b.pending = client.Pending{}
	b.pendingUser = ""
	b.closeWindow()
	return errors.Join(err, b.remember(""))
}

// Close disconnects the workspace, stops playback, and discards its pending
// message. A saved device ticket remains available for the next window.
func (b *Bridge) Close() {
	b.actions.Lock()
	defer b.actions.Unlock()
	b.pending = client.Pending{}
	b.pendingUser = ""
	b.closeWindow()
}
func (b *Bridge) closeWindow() {
	b.stopVideo()
	b.cancelRetry()
	b.state.end(0, "")
	b.link.Close()
	b.notify()
}

func (b *Bridge) action(fn func(*client.Client) error) error {
	b.actions.Lock()
	defer b.actions.Unlock()
	c, err := b.link.Current()
	if err != nil {
		return err
	}
	return fn(c)
}

// Refresh rereads the recipient and bookmark lists and updates the workspace
// only after both reads succeed.
func (b *Bridge) Refresh() error {
	return b.action(func(c *client.Client) error {
		peers, err := c.Recipients()
		if err != nil {
			return err
		}
		saved, err := c.SavedMessages()
		if err != nil {
			return err
		}
		b.update(b.id, func(v *Workspace) { v.directory(peers); v.bookmarks(saved) })
		return nil
	})
}

// Send publishes body to the room when recipient is empty. Otherwise recipient
// is an online session handle. Retrying the same unacknowledged room message
// for the same profile reuses its operation ID.
func (b *Bridge) Send(recipient, body string) error {
	return b.action(func(c *client.Client) error {
		var user string
		if recipient == "" {
			user = b.View().Name
			if user == b.pendingUser && body == b.pending.Body {
				c.SetPending(b.pending)
			} else {
				c.SetPending(client.Pending{})
			}
		}
		m, err := c.Post(recipient, body)
		if err != nil {
			if recipient == "" {
				b.pending = c.Pending()
				b.pendingUser = user
			}
			return err
		}
		if recipient == "" {
			b.pending = client.Pending{}
			b.pendingUser = ""
		}
		b.update(b.id, func(v *Workspace) { v.merge(m) })
		return nil
	})
}

// SaveMessage bookmarks a stored room message by message ID. A failed list
// refresh after a confirmed save leaves the previous list and sets a notice.
func (b *Bridge) SaveMessage(id int) error {
	return b.editBookmarks(func(c *client.Client) error { return c.SaveMessage(id) })
}

// RemoveBookmark removes a saved item by bookmark ID. A failed list refresh
// after a confirmed removal leaves the previous list and sets a notice.
func (b *Bridge) RemoveBookmark(id int) error {
	return b.editBookmarks(func(c *client.Client) error { return c.RemoveBookmark(id) })
}

func (b *Bridge) editBookmarks(edit func(*client.Client) error) error {
	return b.action(func(c *client.Client) error {
		if err := edit(c); err != nil {
			return err
		}
		// The change has already been confirmed. Refreshing the list does not repeat the write.
		saved, err := c.SavedMessages()
		b.update(b.id, func(v *Workspace) { v.afterBookmarkEdit(saved, err) })
		return nil
	})
}
