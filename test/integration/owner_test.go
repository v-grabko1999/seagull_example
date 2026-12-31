package integration

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull-rpc/cluster"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/internal/service"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

func TestRevokeAfterReservationBeforePublish(t *testing.T) {
	d := newDemoCluster(t, false)
	c := d.dial(t, "Yuriy", nil)
	started, release := make(chan struct{}), make(chan struct{})
	var first sync.Once
	d.customChat(t, func(next service.Auth) service.Auth {
		return checkPost(func(r rpc.Request) (service.Actor, error) {
			actor, err := next.Check(r)
			if err == nil {
				first.Do(func() {
					close(started)
					select {
					case <-r.Done():
					case <-release:
					}
				})
			}
			return actor, err
		})
	}, nil)
	old := c.Conn.Session()
	done := make(chan error, 1)
	go func() { _, err := c.Post("delayed"); done <- err }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("write did not reach the worker")
	}
	d.expect(t, executions{}, 0, 1)
	if err := c.Logout(false); err != nil {
		t.Fatal(err)
	}
	if c.Conn.Session().ID() == old.ID() || old.Context().Err() == nil {
		t.Fatal("logout did not retire the old session")
	}
	// Reuse the account after reset. Comparing names alone would wrongly
	// authorize the pending mutation under the new session.
	if _, err := c.Enter("Yuriy", "test-only-password", false); err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case err := <-done:
		var denial *rpc.Error
		// The old call can lose its connection before the worker reports denial.
		if !errors.Is(err, context.Canceled) && !errors.Is(err, rpc.ErrEndpointClosed) && (!errors.As(err, &denial) || denial.Code != 403) {
			t.Fatal("unexpected reply to a revoked session", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stuck publish")
	}
	d.wait(t, func(m map[string]cluster.Status) bool { return m["c"].Busy == 0 })
	var h contracts.History
	if err := c.Chat().History(&contracts.HistoryRequest{}, &h); err != nil || len(h.Messages) != 0 {
		t.Fatal(h, err)
	}
}

func TestAuthLossDuringCheck(t *testing.T) {
	d := newDemoCluster(t, false)
	c := d.dial(t, "Mila", nil)
	started := make(chan struct{})
	w := d.customChat(t, func(service.Auth) service.Auth {
		return checkPost(func(r rpc.Request) (service.Actor, error) {
			close(started)
			<-r.Done()
			return service.Actor{}, r.Err()
		})
	}, nil)
	done := make(chan error, 1)
	go func() { _, err := c.Post("check"); done <- err }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no Auth call")
	}
	w.Close()
	var problem *rpc.Error
	select {
	case err := <-done:
		if !errors.As(err, &problem) || problem.Code != cluster.UnknownOutcome {
			t.Fatal("lost admission reply", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stuck admission")
	}
	d.wait(t, func(m map[string]cluster.Status) bool { return len(m) == 0 })
	d.expect(t, executions{}, 0, 0)
	d.join(t, "c", 1, "chat")
	if got, err := c.Post("check"); err != nil || got.ID != 1 {
		t.Fatal(got, err)
	}
	d.expect(t, executions{}, 0, 1)
}

func TestDistributedChatWithPrivateMessagesAndVideo(t *testing.T) {
	d := newDemoCluster(t, false)
	d.join(t, "both", 2, "chat-video")
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	updates := make(chan testkit.Event, 4)
	a := d.dial(t, "Solomiya", nil)
	b := d.dial(t, "Marko", func(m testkit.Event) { updates <- m })
	recipients, err := a.Recipients()
	if err != nil || len(recipients) != 1 || recipients[0].Name != "Marko" {
		t.Fatal(recipients, err)
	}
	private, err := a.SendDirect(ctx, recipients[0].ID, "direct", "direct1")
	if err != nil {
		t.Fatal(err)
	}
	public, err := a.Post("public")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []testkit.Event{private, public} {
		select {
		case got := <-updates:
			if got.OperationID != want.OperationID || got.Author != "Solomiya" || got.Recipient != want.Recipient || got.Body != want.Body {
				t.Fatal("notification", got, want)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	var h contracts.History
	if err := b.Chat().History(&contracts.HistoryRequest{}, &h); err != nil || len(h.Messages) != 1 || h.Messages[0] != public.Message {
		t.Fatal(h, err)
	}
	if err := b.Bookmarks().Save(&contracts.BookmarksSaveRequest{MessageID: public.ID}, &contracts.BookmarksSaveResponse{}); err != nil {
		t.Fatal(err)
	}
	var list contracts.BookmarksListResponse
	if err := a.Bookmarks().List(&contracts.BookmarksListRequest{}, &list); err != nil || len(list.Items) != 0 {
		t.Fatal("private bookmark leaked", list, err)
	}
	if err := b.Bookmarks().List(&contracts.BookmarksListRequest{}, &list); err != nil || len(list.Items) != 1 || list.Items[0].Body != public.Body {
		t.Fatal(list, err)
	}
	// The combined node must recheck its grant throughout the stream. Revoke access after the first MP4 header.
	before := d.calls()
	s, err := b.Conn.OpenStream(ctx, "Video.Play", contracts.PlayRequest{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	header := make([]byte, 16)
	if _, err := io.ReadFull(s, header); err != nil || !bytes.Equal(header[4:8], []byte("ftyp")) {
		t.Fatal("video header", header, err)
	}
	if err := b.Logout(false); err != nil {
		t.Fatal(err)
	}
	if err := s.Result(&contracts.PlayResponse{}); err == nil || ctx.Err() != nil {
		t.Fatal("video after logout", err)
	}
	d.expect(t, before, 1, 0)
}

// A History reservation grants no right to publish, even on a Chat worker.
func TestReadCannotInvokePrivateWrite(t *testing.T) {
	d := newDemoCluster(t, false)
	c := d.dial(t, "Nelya", nil)
	d.customChat(t, func(next service.Auth) service.Auth {
		return checkPost(func(r rpc.Request) (service.Actor, error) {
			if err := cluster.CallDependency(r, "Dependency.ChatData.Publish", struct{}{}, &contracts.Message{}); err == nil {
				return service.Actor{}, errors.New("private write allowed")
			}
			return next.Check(r)
		})
	}, nil)
	for _, method := range []string{"Chat.History", "VirtualChat.History"} {
		var out contracts.History
		if err := c.Conn.Call(t.Context(), method, struct{}{}, &out); err != nil || len(out.Messages) != 0 {
			t.Fatal(method, out, err)
		}
	}
	d.expect(t, executions{}, 0, 2)
}
