package core

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/JayaSuryaOolio/conveyor/internal/store"
)

// SpawnChildren creates a backlog child task per "title | description" line, with the parent's repos (same primary)
// and parent_id set, plus the parent's epic:<name> label when it is an epic member. A "[todo]" prefix on the title creates it
// in todo instead, so the dispatcher starts it. A "[stack]" prefix (in either order with "[todo]") stacks the child on the parent's branch (see stackChild). A line without a description is skipped and reported in the error: the child's agent needs one.
func SpawnChildren(db *sql.DB, parent store.Task, lines []string) ([]store.Task, error) {
	var out []store.Task
	var errs []error
	for _, line := range lines {
		title, desc, _ := strings.Cut(line, "|")
		title, desc = strings.TrimSpace(title), strings.TrimSpace(desc)
		status := store.StatusBacklog
		stack := false
		for { // [todo] and [stack] in any order
			if rest, ok := strings.CutPrefix(title, "[todo]"); ok {
				title, status = strings.TrimSpace(rest), store.StatusTodo
			} else if rest, ok := strings.CutPrefix(title, "[stack]"); ok {
				title, stack = strings.TrimSpace(rest), true
			} else {
				break
			}
		}
		if title == "" {
			continue
		}
		if desc == "" {
			errs = append(errs, fmt.Errorf("spawn %q: no description (use `spawn: title | description`)", title))
			continue
		}
		links := make([]store.TaskRepo, len(parent.Repos))
		for i, r := range parent.Repos {
			links[i] = store.TaskRepo{RepoID: r.RepoID, IsPrimary: r.IsPrimary, Branch: slug(title, 40)}
		}
		createAs := status
		if stack {
			createAs = store.StatusBacklog // promoted after it is wired, so the dispatcher never sees it unstacked
		}
		t, err := store.CreateTask(db, store.Task{Title: title, Description: desc, Status: createAs, ParentID: &parent.ID}, links)
		if err != nil {
			errs = append(errs, fmt.Errorf("spawn %q: %w", title, err))
			continue
		}
		if name := store.EpicName(parent); name != "" {
			if err := store.SetPrefixedLabel(db, t.ID, store.PrefixEpic+name); err != nil {
				errs = append(errs, fmt.Errorf("spawn %q: epic label: %w", title, err))
			}
		}
		if stack {
			if err := stackChild(db, parent.ID, t.ID); err != nil {
				errs = append(errs, fmt.Errorf("spawn %q: stack: %w", title, err))
			} else if status == store.StatusTodo {
				if t, err = store.UpdateTaskStatus(db, t.ID, status, store.ActorHuman); err != nil {
					errs = append(errs, fmt.Errorf("spawn %q: start: %w", title, err))
				}
			}
		}
		out = append(out, t)
	}
	return out, errors.Join(errs...)
}

// stackChild makes the child start on the parent's unmerged branch: the `stack` label plus a `parent blocks child` link
// (harness.Restack rebases the child once the parent is in review).
func stackChild(db *sql.DB, parentID, childID int64) error {
	if err := store.AddLabel(db, childID, store.LabelStack); err != nil {
		return err
	}
	return store.AddLink(db, parentID, childID, store.LinkBlocks)
}
