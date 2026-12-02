package harness

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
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
// branch while it is open, and off it onto origin/<default> once it is done (its PR merged). A dirty
// worktree, a rebase already in progress or a conflict leaves the branch as it was. It returns a note
// for the agent about what it did not do, or "".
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
		return fmt.Sprintf("%s (stack:%s) was cancelled, so Conveyor no longer rebases onto it; decide with the human whether to keep its commits.", key, key)
	}
	var notes []string
	note := func(repo, format string, a ...any) { notes = append(notes, repo+": "+fmt.Sprintf(format, a...)) }
	for _, tr := range t.Repos {
		i := slices.IndexFunc(base.Repos, func(b store.TaskRepo) bool { return b.RepoID == tr.RepoID })
		if tr.WorktreePath == nil || i < 0 {
			continue
		}
		wt, bb := *tr.WorktreePath, base.Repos[i].Branch
		if rebasing(wt) {
			note(tr.RepoName, "a rebase is in progress; finish or abort it, then rebase onto %s", bb)
			continue
		}
		if out, err := workspace.Git(wt, "status", "--porcelain", "--untracked-files=no"); err != nil || out != "" {
			note(tr.RepoName, "the worktree is not clean, so it was not rebased onto %s; commit, then rebase", bb)
			continue
		}
		if _, err := workspace.Git(wt, "rev-parse", "--verify", "--quiet", "refs/heads/"+bb); err != nil {
			note(tr.RepoName, "branch %s is gone, so it was not rebased; check for %s's commits yourself", bb, key)
			continue
		}
		args := []string{"rebase", "--fork-point", bb} // the reflog finds the old base after KEY's branch is rewritten
		if base.Status == store.StatusDone {
			repo, err := store.GetRepoByName(db, tr.RepoName)
			if err != nil {
				note(tr.RepoName, "%v", err)
				continue
			}
			onto := "origin/" + repo.DefaultBranch
			if _, err := workspace.Git(wt, "fetch", "origin", repo.DefaultBranch); err != nil {
				note(tr.RepoName, "%v; not rebased onto %s", err, onto)
				continue
			}
			fp, err := workspace.Git(wt, "merge-base", "--fork-point", bb, "HEAD")
			if err != nil {
				fp, err = workspace.Git(wt, "merge-base", bb, "HEAD")
			}
			if err != nil {
				note(tr.RepoName, "%v", err)
				continue
			}
			if _, err := workspace.Git(wt, "merge-base", "--is-ancestor", fp, onto); err == nil {
				continue // already off KEY's commits (or they were merged as they are)
			}
			args = []string{"rebase", "--onto", onto, fp}
		}
		if _, err := workspace.Git(wt, args...); err != nil {
			workspace.Git(wt, "rebase", "--abort") // ours: nothing was in progress before
			note(tr.RepoName, "%v; run that rebase yourself and resolve the conflicts", err)
		}
	}
	if len(notes) == 0 {
		return ""
	}
	return "Conveyor did not rebase this task's branch for stack:" + key + ":\n- " + strings.Join(notes, "\n- ")
}

// rebasing reports whether wt has a rebase in progress.
func rebasing(wt string) bool {
	for _, d := range []string{"rebase-merge", "rebase-apply"} {
		if p, err := workspace.Git(wt, "rev-parse", "--git-path", d); err == nil {
			if !filepath.IsAbs(p) {
				p = filepath.Join(wt, p)
			}
			if _, err := os.Stat(p); err == nil {
				return true
			}
		}
	}
	return false
}
