package core

import (
	"fmt"
	"slices"
	"strings"

	"github.com/JayaSuryaOolio/conveyor/internal/store"
)

// pair resolves two task keys to ids.
func (s *Service) pair(a, b string) (int64, int64, error) {
	ta, err := store.GetTaskByKey(s.DB, a)
	if err != nil {
		return 0, 0, err
	}
	tb, err := store.GetTaskByKey(s.DB, b)
	if err != nil {
		return 0, 0, err
	}
	return ta.ID, tb.ID, nil
}

// Link records "from <kind> to" (kind: blocks, relates).
func (s *Service) Link(from, kind, to string) error {
	a, b, err := s.pair(from, to)
	if err != nil {
		return err
	}
	return store.AddLink(s.DB, a, b, kind)
}

// Unlink removes "from <kind> to".
func (s *Service) Unlink(from, kind, to string) error {
	a, b, err := s.pair(from, to)
	if err != nil {
		return err
	}
	return store.RemoveLink(s.DB, a, b, kind)
}

// SetParent makes the task with key parent (empty: none) the parent of key. Keys don't change.
func (s *Service) SetParent(key, parent string) error {
	t, err := store.GetTaskByKey(s.DB, key)
	if err != nil {
		return err
	}
	if parent == "" {
		return store.SetParent(s.DB, t.ID, nil)
	}
	p, err := store.GetTaskByKey(s.DB, parent)
	if err != nil {
		return err
	}
	return store.SetParent(s.DB, t.ID, &p.ID)
}

// AdoptChild makes child a sub-task of parent, refusing to silently move a task that
// already has a different parent (the UI's "is parent of"). SetParent is the explicit re-parent.
func (s *Service) AdoptChild(parent, child string) error {
	c, err := store.GetTaskByKey(s.DB, child)
	if err != nil {
		return err
	}
	p, err := store.GetTaskByKey(s.DB, parent)
	if err != nil {
		return err
	}
	if c.ParentID != nil && *c.ParentID != p.ID {
		return fmt.Errorf("%s already has a parent; re-parent it explicitly", child)
	}
	return store.SetParent(s.DB, c.ID, &p.ID)
}

// SourceApprovedLabel marks the "spec approved" comment the 'approved' label queues.
const SourceApprovedLabel = "label:approved"

func isArchiveTree(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), store.LabelArchiveTree)
}

func isApproved(name string) bool { return strings.EqualFold(strings.TrimSpace(name), store.LabelApproved) }

// AddLabel puts a label (created if new) on the task with key. Newly adding 'approved' queues a
// "spec approved" human comment: like a typed one it waits out comment_debounce_secs, then starts the task.
// It does not pass an epic's gate; that stays the Approve button (an epic stage move can't be withdrawn).
func (s *Service) AddLabel(key, name string) error {
	t, err := store.GetTaskByKey(s.DB, key)
	if err != nil {
		return err
	}
	had := slices.ContainsFunc(t.Labels, isApproved)
	hadTree := slices.ContainsFunc(t.Labels, isArchiveTree)
	if err := store.AddLabel(s.DB, t.ID, name); err != nil {
		return err
	}
	if isArchiveTree(name) {
		if hadTree { // already applied: later sub-tasks are not archived
			return nil
		}
		return s.archiveTree(t, true)
	}
	if had || !isApproved(name) {
		return nil
	}
	_, err = s.AddCommentVia(key, store.AuthorHuman, SourceApprovedLabel, "spec approved", Note)
	return err
}

// RemoveLabel takes a label off the task with key. Removing 'approved' withdraws its queued
// "spec approved" comment if no run has taken it yet.
func (s *Service) RemoveLabel(key, name string) error {
	t, err := store.GetTaskByKey(s.DB, key)
	if err != nil {
		return err
	}
	hadTree := slices.ContainsFunc(t.Labels, isArchiveTree)
	if err := store.RemoveLabel(s.DB, t.ID, name); err != nil {
		return err
	}
	if isArchiveTree(name) {
		if !hadTree {
			return nil
		}
		return s.archiveTree(t, false)
	}
	if !isApproved(name) {
		return nil
	}
	if n, err := store.DeleteQueuedBySource(s.DB, t.ID, SourceApprovedLabel); err != nil || n == 0 {
		return err
	}
	return store.ReleaseIfNothingQueued(s.DB, t.ID)
}

// archiveTree archives t and all its sub-tasks (on), or restores each one's earlier status (off).
// Sub-tasks added later are not touched. Active runs are ended first when archiving.
func (s *Service) archiveTree(t store.Task, on bool) error {
	kids, err := store.Descendants(s.DB, t.ID)
	if err != nil {
		return err
	}
	for i, k := range append([]store.Task{t}, kids...) {
		if !on && i > 0 && slices.ContainsFunc(k.Labels, isArchiveTree) { // its own label still holds
			continue
		}
		if on {
			runs, err := s.autoRuns(k.ID)
			if err != nil {
				return err
			}
			if err := s.endRuns(runs); err != nil {
				return err
			}
		}
		if _, err := store.SetArchived(s.DB, k.ID, on); err != nil {
			return fmt.Errorf("%s: %w", k.Key, err)
		}
	}
	return nil
}
