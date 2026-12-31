package integration

import (
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull_example/contracts"
)

// Compiled into each snapshot with go test -overlay by test/versions.mjs.
func TestCrossServer(t *testing.T) {
	url, calls := versionServer(t)
	cmd := exec.CommandContext(t.Context(), os.Getenv("VERSION_CLIENT"), "-test.run=^TestCrossClient$", "-test.timeout=25s")
	cmd.Env = append(os.Environ(), "VERSION_SERVER="+url)
	if buf, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("client failed: %v: %s", err, buf)
	}
	if calls() < 4 {
		t.Fatal("worker not used")
	}
}

func TestCrossClient(t *testing.T) {
	url := os.Getenv("VERSION_SERVER")
	c, err := dialWS(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	state, err := c.Enter("Тест", "test-password", true)
	if err != nil {
		t.Fatal(err)
	}
	var m contracts.Message
	q := contracts.SendRequest{Operation: contracts.Operation{OperationID: "version-test"}, Text: contracts.Text{Body: "між версіями"}}
	if err = c.Chat().Send(&q, &m); err != nil || m.ID != 1 || m.OperationID != q.OperationID {
		t.Fatal(m, err)
	}
	if err = c.Bookmarks().Save(&contracts.BookmarksSaveRequest{MessageID: m.ID}, &contracts.BookmarksSaveResponse{}); err != nil {
		t.Fatal(err)
	}
	var saved contracts.BookmarksListResponse
	if err = c.Bookmarks().List(&contracts.BookmarksListRequest{}, &saved); err != nil || len(saved.Items) != 1 || saved.Items[0].Body != m.Body {
		t.Fatal(saved, err)
	}
	for range 2 {
		st, err := versionConn(c).OpenStream(t.Context(), "VirtualChat.Export", struct{}{})
		if err != nil {
			t.Fatal(err)
		}
		var out contracts.ChatExportResponse
		err = st.Result(&out)
		st.Close()
		if err != nil || out.Count != 1 {
			t.Fatal(out.Count, err)
		}
	}
	c2, err := dialWS(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	if _, err = c2.Resume(state.Ticket); err != nil {
		t.Fatal(err)
	}
	var history contracts.History
	if err = c2.Chat().History(&contracts.HistoryRequest{}, &history); err != nil || len(history.Messages) != 1 || history.Messages[0].Body != m.Body {
		t.Fatal(history, err)
	}
	if err = c2.Logout(true); err != nil {
		t.Fatal(err)
	}
	limit := time.Now().Add(5 * time.Second)
	for {
		if _, err = c.Recipients(); err != nil {
			break
		}
		if time.Now().After(limit) {
			t.Fatal("not revoked")
		}
	}
}
