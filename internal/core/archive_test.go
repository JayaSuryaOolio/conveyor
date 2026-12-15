package core

import (
	"testing"

	"github.com/JayaSuryaOolio/conveyor/internal/store"
)

func TestArchiveTreeLabel(t *testing.T) {
	s := newSvc(t)
	mk := func(parent string, start bool) store.Task {
		tk, err := s.CreateTask(NewTaskInput{Title: "t", Repos: []string{"a"}, ParentKey: parent, Start: start})
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	seed := func(id int64, st string) {
		if _, err := s.DB.Exec(`UPDATE tasks SET status=? WHERE id=?`, st, id); err != nil {
			t.Fatal(err)
		}
	}
	st := func(id int64) store.Status {
		tk, _ := store.GetTask(s.DB, id)
		return tk.Status
	}
	root := mk("", false)
	kid := mk(root.Key, true) // todo
	grand := mk(kid.Key, false)
	parked := mk(root.Key, false) // archived by hand before
	other := mk("", true)
	seed(grand.ID, "done")
	seed(parked.ID, "archived")
	if err := s.AddLabel(root.Key, "archived:*"); err != nil {
		t.Fatal(err)
	}
	late := mk(root.Key, false) // added after: untouched, also by a second add
	if err := s.AddLabel(root.Key, "Archived:*"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{root.ID, kid.ID, grand.ID} {
		if st(id) != store.StatusArchived {
			t.Fatalf("task %d: %s", id, st(id))
		}
	}
	if st(other.ID) != store.StatusTodo || st(late.ID) != store.StatusBacklog {
		t.Fatal("unrelated or later task changed")
	}
	if err := s.RemoveLabel(root.Key, "archived:*"); err != nil {
		t.Fatal(err)
	}
	if st(root.ID) != store.StatusBacklog || st(kid.ID) != store.StatusTodo || st(grand.ID) != store.StatusDone || st(parked.ID) != store.StatusArchived {
		t.Fatalf("restore: %s %s %s %s", st(root.ID), st(kid.ID), st(grand.ID), st(parked.ID))
	}
	// removing an absent label must not un-archive a hand-parked task
	seed(kid.ID, "archived")
	if err := s.RemoveLabel(kid.Key, "archived:*"); err != nil {
		t.Fatal(err)
	}
	if st(kid.ID) != store.StatusArchived {
		t.Fatal("absent label un-archived task")
	}
}
