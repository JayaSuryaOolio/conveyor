package harness

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/JayaSuryaOolio/conveyor/internal/store"
	"github.com/JayaSuryaOolio/conveyor/internal/workspace"
)

// PrefixStack is the stack:<KEY> label: the task builds on KEY's unmerged branch. KEY in review no
// longer blocks it, and Restack rebases its branch onto KEY's before each run.
const PrefixStack = "stack:"

// StackOn returns the key of the task t stacks on, or "".
func StackOn(t store.Task) string { return strings.ToUpper(store.LabelValue(t, PrefixStack)) }

// OpenBlockers is store.OpenBlockers without the stacked-on task while it is in review.
func OpenBlockers(db *sql.DB, t store.Task) ([]string, error) {
	keys, err := store.OpenBlockers(db, t.ID)
	if on := StackOn(t); err == nil && slices.Contains(keys, on) {
		if base, err := store.GetTaskByKey(db, on); err == nil && base.Status == store.StatusReview {
			keys = slices.DeleteFunc(keys, func(k string) bool { return k == on })
		}
	}
	return keys, err
}

// Restack rebases each of t's worktrees that shares a repo with the stacked-on task: onto that task's
// branch while it is open, and off it onto origin/<default> once it is done (its PR merged).
// A cancelled base is left alone. It returns a note for the agent about what it could not do, or "".
func Restack(db *sql.DB, t store.Task) string {
	key := StackOn(t)
	if key == "" {
		return ""
	}
	base, err := store.GetTaskByKey(db, key)
	if err != nil {
		return fmt.Sprintf("Conveyor could not restack onto %s: %v.", key, err)
	}
	if base.Status == store.StatusCancelled {
		return ""
	}
	var notes []string
	for _, tr := range t.Repos {
		i := slices.IndexFunc(base.Repos, func(b store.TaskRepo) bool { return b.RepoID == tr.RepoID })
		if tr.WorktreePath == nil || i < 0 {
			continue
		}
		wt, bb := *tr.WorktreePath, base.Repos[i].Branch
		if _, err := workspace.Git(wt, "rev-parse", "--verify", "--quiet", "refs/heads/"+bb); err != nil {
			continue // the base branch is gone: nothing to stack on or strip
		}
		args := []string{"rebase", "--autostash", "--fork-point", bb} // the reflog finds the old base after KEY's branch is rewritten
		if base.Status == store.StatusDone {
			if _, err := workspace.Git(wt, "merge-base", "--is-ancestor", bb, "HEAD"); err != nil {
				continue // already moved off the base branch
			}
			repo, err := store.GetRepoByName(db, tr.RepoName)
			if err != nil {
				notes = append(notes, fmt.Sprintf("%s: %v", tr.RepoName, err))
				continue
			}
			workspace.Git(wt, "fetch", "origin", repo.DefaultBranch)
			args = []string{"rebase", "--autostash", "--onto", "origin/" + repo.DefaultBranch, bb}
		}
		if _, err := workspace.Git(wt, args...); err != nil {
			workspace.Git(wt, "rebase", "--abort")
			notes = append(notes, fmt.Sprintf("%s: %v; run that rebase yourself and resolve the conflicts", tr.RepoName, err))
		}
	}
	if len(notes) == 0 {
		return ""
	}
	return "Conveyor could not rebase this task's branch for stack:" + key + ":\n- " + strings.Join(notes, "\n- ")
}
