package room_test

import (
	"bytes"
	"strings"
	"testing"
)

func TestTranscript(t *testing.T) {
	r, _, _, _, _ := setupRoom(t)
	ctx := t.Context()
	for range 2 {
		if _, _, err := r.Add(ctx, "grant", "a", "not-for-export", "two\nlines"); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	count, err := r.WriteTranscript(ctx, &out)
	if err != nil || count != 1 || !strings.Contains(out.String(), `"author":"a","body":"two\nlines"`) || strings.Contains(out.String(), "not-for-export") {
		t.Fatal(count, err, out.String())
	}
}
