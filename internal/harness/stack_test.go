package harness

import (
	"os"
	"os/exec"
	"path/filepath"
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
	a, b := newTask("a"), newTask("b")
	setStatus := func(s store.Status) { db.Exec(`UPDATE tasks SET status=? WHERE id=?`, s, a.ID) }
	commit := func(dir, file, body string, extra ...string) {
		exec.Command("sh", "-c", "printf '"+body+"' > "+filepath.Join(dir, file)).Run()
		git(t, dir, "add", ".")
		git(t, dir, append([]string{"commit", "-qm", file}, extra...)...)
	}
	count := func(dir, rng string) string {
		out, _ := exec.Command("git", "-C", dir, "rev-list", "--count", rng).Output()
		return strings.TrimSpace(string(out))
	}

	// A's branch has one commit; B's worktree starts from origin/main like a fresh Conveyor worktree.
	aBranch, bWT := a.Repos[0].Branch, filepath.Join(t.TempDir(), "b")
	git(t, wt, "checkout", "-q", "-b", aBranch, "main")
	commit(wt, "a.txt", "one")
	git(t, wt, "worktree", "add", "-q", "-b", b.Repos[0].Branch, bWT, "origin/main")
	commit(bWT, "b.txt", "b")
	store.AddLink(db, a.ID, b.ID, store.LinkBlocks)

	// Without the label, A in review still blocks B; Restack is a no-op.
	setStatus(store.StatusReview)
	b, _ = store.GetTask(db, b.ID)
	b.Repos[0].WorktreePath = &bWT
	if k, _ := OpenBlockers(db, b); len(k) != 1 || Restack(db, b) != "" {
		t.Fatalf("unlabelled: blockers %v", k)
	}

	store.AddLabel(db, b.ID, "stack:"+strings.ToLower(a.Key))
	b, _ = store.GetTask(db, b.ID)
	b.Repos[0].WorktreePath = &bWT
	setStatus(store.StatusTodo)
	if k, _ := OpenBlockers(db, b); len(k) != 1 {
		t.Fatalf("A todo should still block: %v", k)
	}
	setStatus(store.StatusReview)
	if k, _ := OpenBlockers(db, b); len(k) != 0 {
		t.Fatalf("A in review should not block a stacked task: %v", k)
	}

	// First run: B moves onto A.
	if n := Restack(db, b); n != "" {
		t.Fatal(n)
	}
	if got := count(bWT, "origin/main..HEAD"); got != "2" {
		t.Fatalf("stacked: %s commits over main, want 2", got)
	}

	// A's commit is rewritten (review fix): B follows without replaying the old one.
	write(t, bWT, "untracked") // untracked files do not stop a restack
	commit(wt, "a.txt", "two", "--amend")
	if n := Restack(db, b); n != "" {
		t.Fatal(n)
	}
	if got := count(bWT, "origin/main..HEAD"); got != "2" || count(bWT, aBranch+"..HEAD") != "1" {
		t.Fatalf("after rewrite: %s commits over main", got)
	}

	// A dirty tree or a rebase in progress is left alone, with a note.
	os.WriteFile(filepath.Join(bWT, "b.txt"), []byte("edited"), 0o644)
	if n := Restack(db, b); !strings.Contains(n, "not clean") {
		t.Fatalf("dirty: %q", n)
	}
	git(t, bWT, "checkout", "--", "b.txt")
	out, _ := exec.Command("git", "-C", bWT, "rev-parse", "--git-path", "rebase-merge").Output()
	rm := strings.TrimSpace(string(out))
	if !filepath.IsAbs(rm) {
		rm = filepath.Join(bWT, rm)
	}
	os.MkdirAll(rm, 0o755)
	if n := Restack(db, b); !strings.Contains(n, "rebase is in progress") || !dirExists(rm) {
		t.Fatalf("rebasing: %q", n)
	}
	os.RemoveAll(rm)

	// A is rewritten again, then squash-merges and is done before B runs: B drops A's old commit and sits on origin/main.
	commit(wt, "a.txt", "three", "--amend")
	git(t, wt, "checkout", "-q", "main")
	git(t, wt, "merge", "-q", "--squash", aBranch)
	git(t, wt, "commit", "-qm", "A (squash)")
	git(t, wt, "push", "-q", "origin", "main")
	setStatus(store.StatusDone)
	if n := Restack(db, b); n != "" {
		t.Fatal(n)
	}
	if got := count(bWT, "origin/main..HEAD"); got != "1" {
		t.Fatalf("after merge: %s commits over main, want 1", got)
	}
	// Idempotent once off A.
	head := func() string {
		out, _ := exec.Command("git", "-C", bWT, "rev-parse", "HEAD").Output()
		return string(out)
	}
	h := head()
	if n := Restack(db, b); n != "" || head() != h {
		t.Fatalf("second strip moved HEAD or noted %q", n)
	}
}

func dirExists(p string) bool { fi, err := os.Stat(p); return err == nil && fi.IsDir() }
