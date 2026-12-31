package desktop

import (
	"errors"
	"github.com/v-grabko1999/seagull_example/clients/apps/wails/internal/client"
	"github.com/v-grabko1999/seagull_example/contracts"
	"testing"
)

func TestWorkspaceOrderDuringLogin(t *testing.T) {
	var w windowState
	w.begin(1)
	msg := contracts.Message{ID: 2, Time: 10, Author: "Lesya", Body: "after"}
	if w.change(1, func(v *Workspace) { v.merge(client.Message{Message: msg}) }) {
		t.Fatal("exposed partial history")
	}
	w.change(1, func(v *Workspace) {
		v.open(client.RoomState{Name: "Lesya", History: []contracts.Message{msg, {ID: 1, Time: 9, Body: "before"}}})
	})
	v := w.snapshot()
	if len(v.Messages) != 2 || v.Messages[0].ID != 1 || !v.Messages[1].Mine {
		t.Fatal(v)
	}
	v.Messages[0].Body = "changed"
	if w.snapshot().Messages[0].Body != "before" {
		t.Fatal("mutable view")
	}
	w.begin(2)
	if w.end(1, "offline") || w.change(1, func(*Workspace) { t.Fatal("stale callback") }) {
		t.Fatal("previous user")
	}
}

func TestBookmarkWriteSurvivesFailedList(t *testing.T) {
	v := Workspace{Name: "Lesya", Saved: []Bookmark{{ID: 3, Body: "Previous entry"}}}
	v.afterBookmarkEdit(nil, errors.New("the list is temporarily unavailable"))
	if len(v.Saved) != 1 || v.Saved[0].ID != 3 || v.Notice == "" {
		t.Fatal("the previous list and notice should remain after the change is confirmed", v)
	}
	v.bookmarks([]contracts.Bookmark{{ID: 5}})
	if len(v.Saved) != 1 || v.Saved[0].ID != 5 || v.Notice != "" {
		t.Fatal("retrying the read did not restore the list", v)
	}
	v.afterBookmarkEdit(nil, nil)
	if len(v.Saved) != 0 || v.Notice != "" {
		t.Fatal("an empty server response should succeed", v)
	}
}
