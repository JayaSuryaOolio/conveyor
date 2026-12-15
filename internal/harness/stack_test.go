package harness

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JayaSuryaOolio/conveyor/internal/store"
)

func TestStack(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	wt := clone(t, "scratch") // the repo checkout; main pushed to origin
	repo, err := store.AddRepo(db, store.Repo{Name: "r", Path: wt, DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	newTask := func(slug string) store.Task {
		tk, err := store.CreateTask(db, store.Task{Title: slug, Status: store.StatusTodo}, []store.TaskRepo{{RepoID: repo.ID, IsPrimary: true, Branch: slug}})
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	setStatus := func(tk store.Task, s store.Status) { db.Exec(`UPDATE tasks SET status=? WHERE id=?`, s, tk.ID) }
	commit := func(dir, file, body string, extra ...string) {
		os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644)
		git(t, dir, "add", "-A")
		git(t, dir, append([]string{"commit", "-qm", file}, extra...)...)
	}
	gitOut := func(dir string, args ...string) string {
		out, _ := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
		return strings.TrimSpace(string(out))
	}

	a, b, c := newTask("a"), newTask("b"), newTask("c")
	aBr, bBr, cBr, bWT := a.Repos[0].Branch, b.Repos[0].Branch, c.Repos[0].Branch, filepath.Join(t.TempDir(), "b")
	git(t, wt, "checkout", "-q", "-b", aBr, "main")
	commit(wt, "a.txt", "one")
	git(t, wt, "worktree", "add", "-q", "-b", bBr, bWT, "origin/main") // like a fresh Conveyor worktree
	commit(bWT, "b.txt", "b")
	store.AddLink(db, a.ID, b.ID, store.LinkBlocks)
	get := func() store.Task {
		tk, _ := store.GetTask(db, b.ID)
		tk.Repos[0].WorktreePath = &bWT
		return tk
	}
	overMain := func() string { return gitOut(bWT, "rev-list", "--count", "--no-merges", "origin/main..HEAD") }
	restack := func() {
		t.Helper()
		if err := Restack(db, get()); err != nil {
			t.Fatal(err)
		}
	}

	// Without the label, A in review still blocks B and Restack does nothing.
	setStatus(a, store.StatusReview)
	if k, _ := OpenBlockers(db, get()); len(k) != 1 || Restack(db, get()) != nil || overMain() != "1" {
		t.Fatalf("unlabelled: blockers %v", k)
	}
	store.AddLabel(db, b.ID, store.LabelStack)
	setStatus(a, store.StatusTodo)
	if k, _ := OpenBlockers(db, get()); len(k) != 1 {
		t.Fatalf("A todo should still block: %v", k)
	}
	setStatus(a, store.StatusReview)
	if k, _ := OpenBlockers(db, get()); len(k) != 0 {
		t.Fatalf("A in review should not block a stacked task: %v", k)
	}

	// First run: B moves onto A; a second call leaves it alone.
	restack()
	if overMain() != "2" || gitOut(bWT, "rev-parse", "--abbrev-ref", "HEAD") != bBr {
		t.Fatalf("stacked: %s commits over main", overMain())
	}
	h := gitOut(bWT, "rev-parse", "HEAD")
	restack()
	if gitOut(bWT, "rev-parse", "HEAD") != h {
		t.Fatal("restack of an up-to-date branch moved it")
	}

	// A is rewritten after review: B follows without replaying the old commit. Untracked files don't stop it.
	os.WriteFile(filepath.Join(bWT, "untracked"), nil, 0o644)
	commit(wt, "a.txt", "two", "--amend")
	restack()
	if overMain() != "2" || gitOut(bWT, "rev-list", "--count", aBr+"..HEAD") != "1" {
		t.Fatalf("after rewrite: %s commits over main", overMain())
	}

	// A second blocker C in review: B sits on both.
	git(t, wt, "checkout", "-q", "-b", cBr, "main")
	commit(wt, "c.txt", "c")
	store.AddLink(db, c.ID, b.ID, store.LinkBlocks)
	setStatus(c, store.StatusReview)
	restack()
	if overMain() != "3" || exec.Command("git", "-C", bWT, "merge-base", "--is-ancestor", aBr, "HEAD").Run() != nil || exec.Command("git", "-C", bWT, "merge-base", "--is-ancestor", cBr, "HEAD").Run() != nil {
		t.Fatalf("two blockers: %s commits over main", overMain())
	}
	h = gitOut(bWT, "rev-parse", "HEAD")
	restack()
	if gitOut(bWT, "rev-parse", "HEAD") != h {
		t.Fatal("restack on two up-to-date blockers moved the branch")
	}

	// C now conflicts with B's commit: nothing moves, B is back on its branch, and the error says so.
	commit(wt, "b.txt", "clash", "--amend")
	err = Restack(db, get())
	if err == nil || !strings.Contains(err.Error(), "conflict") || gitOut(bWT, "rev-parse", "HEAD") != h || gitOut(bWT, "rev-parse", "--abbrev-ref", "HEAD") != bBr {
		t.Fatalf("conflict: err %v", err)
	}
	git(t, wt, "rm", "-q", "b.txt")
	git(t, wt, "commit", "-q", "--amend", "--no-edit")

	// A dirty tree is refused.
	os.WriteFile(filepath.Join(bWT, "b.txt"), []byte("edited"), 0o644)
	if err := Restack(db, get()); err == nil || !strings.Contains(err.Error(), "uncommitted") || !strings.Contains(err.Error(), "b.txt") {
		t.Fatalf("dirty: %v", err)
	}
	git(t, bWT, "checkout", "--", "b.txt")

	// A and C squash-merge and are done (their last rewrite never restacked): B drops their commits and sits on origin/main.
	git(t, wt, "checkout", "-q", "main")
	for _, br := range []string{aBr, cBr} {
		git(t, wt, "merge", "-q", "--squash", br)
		git(t, wt, "commit", "-qm", "squash "+br)
	}
	git(t, wt, "push", "-q", "origin", "main", aBr, cBr)
	git(t, wt, "branch", "-q", "-D", aBr, cBr) // merged branches deleted locally; origin/<branch> remains
	setStatus(a, store.StatusDone)
	setStatus(c, store.StatusDone)
	restack()
	if overMain() != "1" {
		t.Fatalf("after merge: %s commits over main, want 1", overMain())
	}
	h = gitOut(bWT, "rev-parse", "HEAD")
	restack()
	if gitOut(bWT, "rev-parse", "HEAD") != h {
		t.Fatal("restack after merge moved the branch again")
	}
}

func TestDirtyError(t *testing.T) {
	e := dirtyError("M bun.lock\n M web/package-lock.json").Error()
	for _, want := range []string{"bun.lock", "package-lock.json", "`bun install`", "`npm install`", "reply yes"} {
		if !strings.Contains(e, want) {
			t.Errorf("missing %q in %s", want, e)
		}
	}
	if e := dirtyError("M main.go").Error(); strings.Contains(e, "reply yes") {
		t.Errorf("offered discard for non-lockfile: %s", e)
	}
}

// A file flagged skip-worktree with local edits that the blocker also changed must not stop the rebuild:
// the edit is carried across when it applies, and kept (rebuild undone, task held) when it does not.
func TestStackHiddenEdits(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	wt := clone(t, "scratch")
	repo, _ := store.AddRepo(db, store.Repo{Name: "r", Path: wt, DefaultBranch: "main"})
	write := func(dir, file, body string) { os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644) }
	read := func(dir, file string) string { b, _ := os.ReadFile(filepath.Join(dir, file)); return string(b) }
	commit := func(dir, file, body string) {
		write(dir, file, body)
		git(t, dir, "add", "-A")
		git(t, dir, "commit", "-qm", file)
	}
	git(t, wt, "checkout", "-q", "main")
	commit(wt, "h.txt", "1\n2\n3\n")
	git(t, wt, "push", "-q", "origin", "main")
	newTask := func(slug string) store.Task {
		tk, err := store.CreateTask(db, store.Task{Title: slug, Status: store.StatusTodo}, []store.TaskRepo{{RepoID: repo.ID, IsPrimary: true, Branch: slug}})
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	a, b := newTask("a"), newTask("b")
	bWT := filepath.Join(t.TempDir(), "b")
	aBr, bBr := a.Repos[0].Branch, b.Repos[0].Branch
	git(t, wt, "checkout", "-q", "-b", aBr, "main")
	commit(wt, "h.txt", "A1\n2\n3\n")
	git(t, wt, "worktree", "add", "-q", "-b", bBr, bWT, "origin/main")
	commit(bWT, "b.txt", "b")
	write(bWT, "h.txt", "1\n2\nlocal3\n")
	git(t, bWT, "update-index", "--skip-worktree", "h.txt")
	store.AddLink(db, a.ID, b.ID, store.LinkBlocks)
	store.AddLabel(db, b.ID, store.LabelStack)
	db.Exec(`UPDATE tasks SET status=? WHERE id=?`, store.StatusReview, a.ID)
	task := func() store.Task { tk, _ := store.GetTask(db, b.ID); tk.Repos[0].WorktreePath = &bWT; return tk }
	flagged := func() bool {
		out, _ := exec.Command("git", "-C", bWT, "ls-files", "-v", "h.txt").Output()
		return strings.HasPrefix(string(out), "S")
	}

	// the edit and the blocker touch different lines: it comes along
	if err := Restack(db, task()); err != nil {
		t.Fatal(err)
	}
	if got := read(bWT, "h.txt"); got != "A1\n2\nlocal3\n" || !flagged() {
		t.Fatalf("clean apply: %q flagged=%v", got, flagged())
	}

	// the blocker now changes the same line: nothing moves, the edit and its flag stay, the error names the file
	before, _ := exec.Command("git", "-C", bWT, "rev-parse", "HEAD").Output()
	commit(wt, "h.txt", "A1\n2\nA3\n")
	err = Restack(db, task())
	var he *HoldError
	after, _ := exec.Command("git", "-C", bWT, "rev-parse", "HEAD").Output()
	if !errors.As(err, &he) || he.Kind != HoldHidden || !slices.Contains(he.Files, "h.txt") || string(before) != string(after) {
		t.Fatalf("conflicting apply: %v", err)
	}
	if got := read(bWT, "h.txt"); got != "A1\n2\nlocal3\n" || !flagged() {
		t.Fatalf("edit lost: %q flagged=%v", got, flagged())
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(bWT), "hidden-edits-r.patch")); err == nil {
		t.Fatal("patch file left behind after a successful put-back")
	}

	// an ordinary dirty file still refuses, as a HoldDirty
	write(bWT, "b.txt", "edited")
	if err := Restack(db, task()); !errors.As(err, &he) || he.Kind != HoldDirty {
		t.Fatalf("dirty: %v", err)
	}
}
