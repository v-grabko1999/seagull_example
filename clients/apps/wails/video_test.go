package desktop

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/v-grabko1999/seagull_example/internal/server"
)

func TestVideoPlayback(t *testing.T) {
	h, stop, err := server.New(t.Context(), http.NotFoundHandler(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	srv := httptest.NewServer(h)
	defer srv.Close()
	b := &Bridge{server: testServer(t, srv.URL), emit: func(string, any) {}}
	defer b.Close()
	if _, err := b.StartVideo(); err == nil {
		t.Fatal("no session")
	}
	if err := b.Enter("Marta", "test-only-123", true); err != nil {
		t.Fatal(err)
	}
	start := func() string {
		id, err := b.StartVideo()
		if err != nil {
			t.Fatal(err)
		}
		chunk, err := b.ReadVideo(id)
		if err != nil {
			t.Fatal(err)
		}
		header, err := base64.StdEncoding.DecodeString(chunk)
		if err != nil || !bytes.Contains(header, []byte("ftyp")) || !bytes.Contains(header, []byte("moov")) {
			t.Fatal("missing header", err)
		}
		return id
	}
	first := start()
	b.StopVideo(first)
	second := start()
	b.StopVideo(first)
	if _, err := b.ReadVideo(first); err == nil {
		t.Fatal("stale player")
	}
	if err := b.Send("", "while watching"); err != nil {
		t.Fatal(err)
	}
	if chunk, err := b.ReadVideo(second); err != nil || chunk == "" {
		t.Fatal("missing video data", err)
	}
	if err := b.Logout(false); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ReadVideo(second); err == nil {
		t.Fatal("stream after logout")
	}
	if err := b.Enter("Marko", "another-test-123", true); err != nil {
		t.Fatal(err)
	}
	third := start()
	if _, err := b.ReadVideo(second); err == nil {
		t.Fatal("previous user's stream became visible after login")
	}
	if block, err := b.ReadVideo(third); err != nil || block == "" {
		t.Fatal("a stale handle interrupted the active stream", err)
	}
}
