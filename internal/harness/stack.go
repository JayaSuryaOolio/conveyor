package harness

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/JayaSuryaOolio/conveyor/internal/store"
	"github.com/JayaSuryaOolio/conveyor/internal/workspace"
)

// Stacked reports whether t has the stack label: its blockers in review stop blocking it, and each run
// starts from their branches (Restack).
func Stacked(t store.Task) bool { return slices.Contains(t.Labels, store.LabelStack) }

// OpenBlockers is store.OpenBlockers without the blockers in review when t is stacked.
func OpenBlockers(db *sql.DB, t store.Task) ([]string, error) {
	keys, err := store.OpenBlockers(db, t.ID)
	if err != nil || !Stacked(t) || len(keys) == 0 {
		return keys, err
	}
	bs, err := store.Blockers(db, t.ID)
	if err != nil {
		return nil, err
	}
	for _, b := range bs {
		if b.Status == store.StatusReview {
			keys = slices.DeleteFunc(keys, func(k string) bool { return k == b.Key })
		}
	}
	return keys, nil
}

// StackBases returns, per repo id, the branches of t's open (not done or cancelled) blockers in that repo, oldest blocker first.
func StackBases(db *sql.DB, t store.Task) (map[int64][]string, error) {
	bs, err := store.Blockers(db, t.ID)
	if err != nil {
		return nil, err
	}
	out := map[int64][]string{}
	for _, b := range bs {
		if b.Status == store.StatusDone || b.Status == store.StatusCancelled {
			continue
		}
		for _, r := range b.Repos {
			out[r.RepoID] = append(out[r.RepoID], r.Branch)
		}
	}
	return out, nil
}

// Restack rebuilds each worktree of a stacked task on its blockers before a run. In a repo with open
// blockers the new base is the oldest blocker's branch with the others' branches merged in; with none
// (all merged) it is origin/<default>. The task's own commits - those not reachable from origin/<default>,
// any blocker's branch, or where a blocker's branch used to be (the fork point, which covers a blocker
// rewritten after review or squash-merged) - are cherry-picked on top. A repo already on its bases is left
// as it is. All or nothing: if any repo is dirty, mid-rebase or conflicts, every worktree stays on its
// old commit and the error says why.
func Restack(db *sql.DB, t store.Task) (err error) {
	if !Stacked(t) {
		return nil
	}
	bs, err := store.Blockers(db, t.ID)
	if err != nil {
		return err
	}
	bases, err := StackBases(db, t)
	if err != nil {
		return err
	}
	type built struct{ wt, branch, old string }
	var done []built
	var lifted []*hiddenEdits
	defer func() { // after the branches moved (or were put back): the local-only edits go back on
		for _, h := range lifted {
			if perr := h.put(); perr != nil && err == nil {
				err = perr
			}
		}
	}()
	restore := func() { // put every moved repo back on its branch at its old commit
		for _, d := range done {
			workspace.Git(d.wt, "checkout", "-q", "-B", d.branch, d.old)
		}
	}
	for _, tr := range t.Repos {
		if tr.WorktreePath == nil {
			continue
		}
		var all []string // every blocker branch in this repo, done ones included
		for _, b := range bs {
			for _, r := range b.Repos {
				if r.RepoID == tr.RepoID && b.Status != store.StatusCancelled {
					all = append(all, r.Branch)
				}
			}
		}
		if len(all) == 0 {
			continue
		}
		old, err := workspace.Git(*tr.WorktreePath, "rev-parse", "HEAD")
		if err != nil {
			return fmt.Errorf("%s: %w", tr.RepoName, err)
		}
		h, err := liftHidden(*tr.WorktreePath, filepath.Join(filepath.Dir(*tr.WorktreePath), "hidden-edits-"+tr.RepoName+".patch"))
		if err != nil {
			restore()
			return fmt.Errorf("%s: %w", tr.RepoName, err)
		}
		if h != nil {
			lifted = append(lifted, h)
		}
		moved, err := rebuild(db, *tr.WorktreePath, tr, bases[tr.RepoID], all)
		if moved {
			done = append(done, built{*tr.WorktreePath, tr.Branch, old})
		}
		if err == nil && moved && h != nil {
			err = h.check()
		}
		if err != nil {
			restore()
			return fmt.Errorf("%s: %w", tr.RepoName, err)
		}
	}
	for _, d := range done { // every repo rebuilt: move the branches
		if _, err := workspace.Git(d.wt, "checkout", "-q", "-B", d.branch); err != nil {
			restore()
			return err
		}
	}
	return nil
}

// rebuild leaves wt detached on the rebuilt commit and reports moved, or leaves it untouched. On an error
// after moving, the caller checks the branch out again.
func rebuild(db *sql.DB, wt string, tr store.TaskRepo, open, all []string) (moved bool, err error) {
	if rebasing(wt) {
		return false, errors.New("a rebase, merge or cherry-pick is in progress; finish or abort it")
	}
	out, err := workspace.Git(wt, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return false, err
	}
	if out != "" {
		return false, dirtyError(out)
	}
	repo, err := store.GetRepoByName(db, tr.RepoName)
	if err != nil {
		return false, err
	}
	main := "origin/" + repo.DefaultBranch
	if _, err := workspace.Git(wt, "fetch", "-q", "origin", repo.DefaultBranch); err != nil {
		return false, err
	}
	exclude := []string{main}
	for _, b := range all {
		ref := "refs/heads/" + b
		if _, err := workspace.Git(wt, "rev-parse", "--verify", "--quiet", ref); err != nil {
			if slices.Contains(open, b) {
				return false, fmt.Errorf("blocker branch %s does not exist", b)
			}
			ref = "refs/remotes/origin/" + b // a merged blocker's local branch was deleted
			if _, err := workspace.Git(wt, "rev-parse", "--verify", "--quiet", ref); err != nil {
				continue // ponytail: no ref left, so a squash-merged blocker's commits get replayed; record tips if that bites
			}
		}
		exclude = append(exclude, ref)
		if fp, err := workspace.Git(wt, "merge-base", "--fork-point", ref, "HEAD"); err == nil {
			exclude = append(exclude, fp)
		}
	}
	notList := append([]string{"--not"}, exclude...)
	out, err = workspace.Git(wt, append([]string{"rev-list", "--topo-order", "--reverse", "--no-merges", "HEAD"}, notList...)...)
	if err != nil {
		return false, err
	}
	own := strings.Fields(out)
	tips := open
	if len(tips) == 0 {
		tips = []string{main}
	}
	// already built: every base is in HEAD and everything else in HEAD is the task's own
	onBases := true
	for _, b := range tips {
		if _, err := workspace.Git(wt, "merge-base", "--is-ancestor", b, "HEAD"); err != nil {
			onBases = false
		}
	}
	if onBases {
		n, _ := workspace.Git(wt, append([]string{"rev-list", "--count", "--no-merges", "HEAD", "--not"}, tips...)...)
		if n == strconv.Itoa(len(own)) {
			return false, nil
		}
	}
	if _, err := workspace.Git(wt, "checkout", "-q", "--detach", tips[0]); err != nil {
		return false, err
	}
	for _, b := range tips[1:] {
		if _, err := workspace.Git(wt, "merge", "-q", "--no-edit", b); err != nil {
			workspace.Git(wt, "merge", "--abort")
			return true, &HoldError{Kind: HoldConflict, Msg: fmt.Sprintf("merging blocker branches %s and %s conflicts", tips[0], b)}
		}
	}
	if len(own) > 0 {
		if _, err := workspace.Git(wt, append([]string{"cherry-pick", "--empty=drop"}, own...)...); err != nil {
			workspace.Git(wt, "cherry-pick", "--abort")
			return true, &HoldError{Kind: HoldConflict, Msg: fmt.Sprintf("the task's commits conflict with %s (%s)", strings.Join(tips, " + "), strings.SplitN(err.Error(), "\n", 2)[0])}
		}
	}
	return true, nil
}

// rebasing reports whether wt is in the middle of a rebase, merge or cherry-pick.
func rebasing(wt string) bool {
	for _, d := range []string{"rebase-merge", "rebase-apply", "MERGE_HEAD", "CHERRY_PICK_HEAD"} {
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

// lockfileCmd maps a regenerated lockfile to the command that writes it back.
var lockfileCmd = map[string]string{"bun.lock": "bun install", "bun.lockb": "bun install", "package-lock.json": "npm install", "pnpm-lock.yaml": "pnpm install", "yarn.lock": "yarn install"}

// HoldError is a Restack failure the dispatcher can turn into a held task with fixes to offer.
type HoldError struct {
	Kind  string // HoldDirty, HoldHidden or HoldConflict
	Files []string
	Msg   string
}

const (
	HoldDirty    = "dirty"    // uncommitted changes in the worktree
	HoldHidden   = "hidden"   // hidden local edits no longer apply on the rebuilt branch
	HoldConflict = "conflict" // the task's commits or the blockers conflict
)

func (e *HoldError) Error() string { return e.Msg }

// dirtyError names the dirty files (first 5) and, for regenerated lockfiles, offers to discard and regenerate them.
func dirtyError(porcelain string) error {
	lines := strings.Split(porcelain, "\n")
	var cmds []string
	for _, l := range lines {
		_, path, _ := strings.Cut(strings.TrimSpace(l), " ")
		if c, ok := lockfileCmd[filepath.Base(strings.TrimSpace(path))]; ok && !slices.Contains(cmds, c) {
			cmds = append(cmds, c)
		}
	}
	if len(lines) > 5 {
		lines = append(lines[:5], fmt.Sprintf("... and %d more", len(lines)-5))
	}
	msg := fmt.Sprintf("the worktree has uncommitted changes (%s); commit or discard them", strings.Join(lines, "; "))
	if len(cmds) > 0 {
		msg += fmt.Sprintf(". Lockfiles are regenerated: reply yes and the agent can discard them (git checkout -- <file>), restack, then run `%s` to bring them back; or do it yourself and move the task to todo", strings.Join(cmds, "`, `"))
	}
	files := make([]string, 0, len(lines))
	for _, l := range strings.Split(porcelain, "\n") {
		_, path, _ := strings.Cut(strings.TrimSpace(l), " ")
		files = append(files, strings.TrimSpace(path))
	}
	return &HoldError{Kind: HoldDirty, Files: files, Msg: msg}
}

// hiddenEdits is the diff of files flagged skip-worktree or assume-unchanged, set aside so a rebuild's
// checkout does not trip over them (git status does not show them, checkout refuses to overwrite them).
type hiddenEdits struct {
	wt, patchFile string
	files         []string
	flags         map[string]string // file -> the update-index flags that hid it
}

// liftHidden sets aside every hidden file that differs from HEAD: the diff goes to patchFile, the flags
// are cleared and the files restored. It returns nil when nothing is hidden or nothing differs.
func liftHidden(wt, patchFile string) (*hiddenEdits, error) {
	out, err := workspace.Git(wt, "ls-files", "-v")
	if err != nil {
		return nil, err
	}
	flags := map[string]string{}
	var flagged []string
	for _, l := range strings.Split(out, "\n") {
		if len(l) < 3 || l[0] == 'H' || l[0] == 'M' || l[0] == 'R' || l[0] == 'C' || l[0] == 'K' || l[0] == '?' {
			continue
		}
		f := l[2:]
		fl := ""
		if l[0] == 'S' || l[0] == 's' {
			fl = "--skip-worktree"
		}
		if l[0] >= 'a' && l[0] <= 'z' {
			fl += " --assume-unchanged"
		}
		flags[f] = strings.TrimSpace(fl)
		flagged = append(flagged, f)
	}
	if len(flagged) == 0 {
		return nil, nil
	}
	setFlags := func(files []string) error {
		for _, f := range files {
			if _, err := workspace.Git(wt, append([]string{"update-index"}, append(strings.Fields(flags[f]), f)...)...); err != nil {
				return err
			}
		}
		return nil
	}
	for _, o := range []string{"--no-skip-worktree", "--no-assume-unchanged"} { // one flag per call: git ignores the second when combined
		if _, err := workspace.Git(wt, append([]string{"update-index", o}, flagged...)...); err != nil {
			return nil, err
		}
	}
	names, err := workspace.Git(wt, append([]string{"diff", "HEAD", "--name-only", "--"}, flagged...)...)
	if err != nil || names == "" {
		return nil, errors.Join(err, setFlags(flagged))
	}
	h := &hiddenEdits{wt: wt, patchFile: patchFile, files: strings.Split(names, "\n"), flags: flags}
	patch, err := exec.Command("git", append([]string{"-C", wt, "diff", "HEAD", "--binary", "--"}, h.files...)...).Output()
	if err == nil {
		err = os.WriteFile(patchFile, patch, 0o644) // kept until the edits are back: they are never lost
	}
	if err == nil {
		_, err = workspace.Git(wt, append([]string{"checkout", "HEAD", "--"}, h.files...)...)
	}
	if err != nil {
		return nil, errors.Join(err, setFlags(flagged))
	}
	// hidden files that match HEAD keep their flag (ponytail: a blocker's change to one of them is not refreshed in the worktree)
	return h, setFlags(slices.DeleteFunc(slices.Clone(flagged), func(f string) bool { return slices.Contains(h.files, f) }))
}

// try applies the diff to the worktree (apply --3way: a blocker's change to other lines of the same file
// is no conflict) and leaves the files staged-clean. On failure the files are back as HEAD has them.
func (h *hiddenEdits) try() error {
	_, err := workspace.Git(h.wt, "apply", "--3way", h.patchFile)
	if err == nil {
		_, err = workspace.Git(h.wt, append([]string{"reset", "-q", "--"}, h.files...)...) // 3way stages the result
	}
	if err != nil {
		workspace.Git(h.wt, append([]string{"reset", "-q", "--"}, h.files...)...)
		workspace.Git(h.wt, append([]string{"checkout", "HEAD", "--"}, h.files...)...)
	}
	return err
}

// check reports a HoldError when the diff does not apply on the worktree's current commit; the worktree is left clean.
func (h *hiddenEdits) check() error {
	if err := h.try(); err != nil {
		return &HoldError{Kind: HoldHidden, Files: h.files, Msg: fmt.Sprintf("your hidden local edits (skip-worktree or assume-unchanged) to %s no longer apply on the rebuilt branch; they are saved as %s", strings.Join(h.files, ", "), h.patchFile)}
	}
	_, err := workspace.Git(h.wt, append([]string{"checkout", "HEAD", "--"}, h.files...)...)
	return err
}

// put re-applies the diff and sets the same flags again. On failure the patch file stays.
func (h *hiddenEdits) put() error {
	if err := h.try(); err != nil {
		return &HoldError{Kind: HoldHidden, Files: h.files, Msg: fmt.Sprintf("could not put your hidden local edits to %s back (%v); they are saved as %s (git apply it, then git update-index --skip-worktree)", strings.Join(h.files, ", "), err, h.patchFile)}
	}
	for _, f := range h.files {
		if _, err := workspace.Git(h.wt, append([]string{"update-index"}, append(strings.Fields(h.flags[f]), f)...)...); err != nil {
			return err
		}
	}
	return os.Remove(h.patchFile)
}
