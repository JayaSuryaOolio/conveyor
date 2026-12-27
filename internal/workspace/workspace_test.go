package workspace

import (
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/JayaSuryaOolio/conveyor/internal/store"
)

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=a@b", "-c", "user.name=t"}, args...)...)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

// mkRepo makes a repo with a bare origin (so origin/main exists).
func mkRepo(t *testing.T, db *sql.DB, root, name string) store.Repo {
	t.Helper()
	p, o := filepath.Join(root, name), filepath.Join(root, name+"-origin.git")
	os.MkdirAll(p, 0o755)
	run(t, p, "init", "-b", "main")
	run(t, p, "commit", "--allow-empty", "-m", "init")
	run(t, root, "init", "--bare", o)
	run(t, p, "remote", "add", "origin", o)
	run(t, p, "push", "origin", "main")
	r, err := store.AddRepo(db, store.Repo{Name: name, Path: p, DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func setup(t *testing.T) (*sql.DB, string, store.Task) {
	t.Helper()
	root := t.TempDir()
	db, err := store.Open(filepath.Join(root, "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	a, b := mkRepo(t, db, root, "a"), mkRepo(t, db, root, "b")
	tk, err := store.CreateTask(db, store.Task{Title: "t", Status: store.StatusBacklog},
		[]store.TaskRepo{{RepoID: a.ID, IsPrimary: true, Branch: "x"}, {RepoID: b.ID, Branch: "x"}})
	if err != nil {
		t.Fatal(err)
	}
	return db, filepath.Join(root, "home"), tk
}

func TestEnsureIdempotent(t *testing.T) {
	db, home, tk := setup(t)
	got, err := Ensure(db, home, tk)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range got.Repos {
		if r.WorktreePath == nil || *r.WorktreePath != filepath.Join(Dir(home, tk.Key), r.RepoName) {
			t.Fatalf("bad path %v", r.WorktreePath)
		}
		br, _ := Git(*r.WorktreePath, "rev-parse", "--abbrev-ref", "HEAD")
		if br != r.Branch {
			t.Fatalf("branch %q want %q", br, r.Branch)
		}
	}
	if PrimaryPath(got) == "" || len(OtherPaths(got)) != 1 {
		t.Fatal("primary/other paths wrong")
	}
	again, err := Ensure(db, home, got)
	if err != nil || PrimaryPath(again) != PrimaryPath(got) {
		t.Fatalf("second call: %v", err)
	}
}

func TestEnsureAdopts(t *testing.T) {
	db, home, tk := setup(t)
	if _, err := Ensure(db, home, tk); err != nil {
		t.Fatal(err)
	}
	fresh, _ := store.GetTask(db, tk.ID) // persisted
	for _, r := range fresh.Repos {
		if r.WorktreePath == nil {
			t.Fatal("not persisted")
		}
		r.WorktreePath = nil // simulate lost DB state, path still on disk
		store.UpdateTaskRepo(db, r)
	}
	fresh, _ = store.GetTask(db, tk.ID)
	got, err := Ensure(db, home, fresh)
	if err != nil || PrimaryPath(got) == "" {
		t.Fatalf("adopt: %v", err)
	}
}

func TestEnsureExistingBranch(t *testing.T) {
	db, home, tk := setup(t)
	a, _ := store.GetRepoByName(db, "a")
	run(t, a.Path, "branch", tk.Repos[0].Branch)
	if _, err := Ensure(db, home, tk); err != nil {
		t.Fatal(err)
	}
}

// A branch checked out elsewhere (here the repo root, with an uncommitted file) is taken over by the
// workspace; the old folder moves to <branch>-stale and keeps its changes.
func TestEnsureFreesCheckedOutBranch(t *testing.T) {
	db, home, tk := setup(t)
	a, _ := store.GetRepoByName(db, "a")
	x := tk.Repos[0].Branch
	run(t, a.Path, "switch", "-c", x)
	os.WriteFile(filepath.Join(a.Path, "wip.txt"), []byte("wip"), 0o644)
	got, err := Ensure(db, home, tk)
	if err != nil {
		t.Fatal(err)
	}
	if br, _ := Git(a.Path, "rev-parse", "--abbrev-ref", "HEAD"); br != x+"-stale" {
		t.Fatalf("root checkout on %q, want %s-stale", br, x)
	}
	if _, err := os.Stat(filepath.Join(a.Path, "wip.txt")); err != nil {
		t.Fatalf("uncommitted file lost: %v", err)
	}
	if br, _ := Git(PrimaryPath(got), "rev-parse", "--abbrev-ref", "HEAD"); br != x {
		t.Fatalf("workspace on %q, want %s", br, x)
	}
}

// A second takeover finds <branch>-stale taken and numbers the next one; a worktree whose folder was
// deleted by hand no longer holds the branch.
func TestEnsureStaleNameTakenAndDeadWorktree(t *testing.T) {
	db, home, tk := setup(t)
	a, _ := store.GetRepoByName(db, "a")
	b, _ := store.GetRepoByName(db, "b")
	x := tk.Repos[0].Branch
	run(t, a.Path, "branch", x+"-stale")
	run(t, a.Path, "switch", "-c", x)
	dead := filepath.Join(t.TempDir(), "dead")
	run(t, b.Path, "worktree", "add", dead, "-b", x)
	os.RemoveAll(dead)
	if _, err := Ensure(db, home, tk); err != nil {
		t.Fatal(err)
	}
	if br, _ := Git(a.Path, "rev-parse", "--abbrev-ref", "HEAD"); br != x+"-stale-2" {
		t.Fatalf("root checkout on %q, want %s-stale-2", br, x)
	}
}

// Two tasks on one branch: the second must not take the branch from the first one's workspace.
func TestEnsureLeavesOtherWorkspaceAlone(t *testing.T) {
	db, home, tk := setup(t)
	first, err := Ensure(db, home, tk)
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateTask(db, store.Task{Title: "u", Status: store.StatusBacklog},
		[]store.TaskRepo{{RepoID: tk.Repos[0].RepoID, IsPrimary: true}})
	if err != nil {
		t.Fatal(err)
	}
	other.Repos[0].Branch = tk.Repos[0].Branch
	if _, err := Ensure(db, home, other); err == nil || !strings.Contains(err.Error(), "another task's workspace") {
		t.Fatalf("want refusal, got %v", err)
	}
	if br, _ := Git(PrimaryPath(first), "rev-parse", "--abbrev-ref", "HEAD"); br != tk.Repos[0].Branch {
		t.Fatalf("first workspace moved to %q", br)
	}
}

// A branch that exists only on origin is tracked, not re-created from the default branch.
func TestEnsureTracksRemoteOnlyBranch(t *testing.T) {
	db, home, tk := setup(t)
	a, _ := store.GetRepoByName(db, "a")
	x := tk.Repos[0].Branch
	run(t, a.Path, "switch", "-c", x)
	run(t, a.Path, "commit", "--allow-empty", "-m", "remote work")
	want, _ := Git(a.Path, "rev-parse", "HEAD")
	run(t, a.Path, "push", "origin", x)
	run(t, a.Path, "switch", "main")
	run(t, a.Path, "branch", "-D", x)
	run(t, a.Path, "update-ref", "-d", "refs/remotes/origin/"+x) // never fetched here
	got, err := Ensure(db, home, tk)
	if err != nil {
		t.Fatal(err)
	}
	if sha, _ := Git(PrimaryPath(got), "rev-parse", "HEAD"); sha != want {
		t.Fatalf("workspace at %s, want origin branch at %s", sha, want)
	}
	if up, _ := Git(PrimaryPath(got), "rev-parse", "--abbrev-ref", x+"@{upstream}"); up != "origin/"+x {
		t.Fatalf("upstream %q, want origin/%s", up, x)
	}
}

func TestKeyFromCwd(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	os.Symlink(real, link)
	nested := filepath.Join(real, "workspaces", "CV-1", "a", "src")
	os.MkdirAll(nested, 0o755)
	for _, home := range []string{real, link} {
		if k := KeyFromCwd(home, nested); k != "CV-1" {
			t.Errorf("home %s: got %q", home, k)
		}
		if k := KeyFromCwd(home, filepath.Join(real, "workspaces", "CV-1")); k != "CV-1" {
			t.Errorf("ws root: got %q", k)
		}
		if k := KeyFromCwd(home, os.TempDir()); k != "" {
			t.Errorf("outside: got %q", k)
		}
		if k := KeyFromCwd(home, filepath.Join(real, "workspaces")); k != "" {
			t.Errorf("workspaces root: got %q", k)
		}
	}
}

func TestRemoveDirty(t *testing.T) {
	db, home, tk := setup(t)
	got, _ := Ensure(db, home, tk)
	os.WriteFile(filepath.Join(PrimaryPath(got), "f"), []byte("x"), 0o644)
	if err := Remove(db, home, got, false); !errors.Is(err, ErrDirty) {
		t.Fatalf("want ErrDirty, got %v", err)
	}
	if err := Remove(db, home, got, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(Dir(home, tk.Key)); !os.IsNotExist(err) {
		t.Fatal("workspace dir remains")
	}
}

// TestRemoveClearsAgentFiles: pruning the worktrees also removes what agents wrote in the
// workspace dir (STATE.md, approach.svg), but keeps attachments the thread links to.
func TestRemoveClearsAgentFiles(t *testing.T) {
	db, home, tk := setup(t)
	got, _ := Ensure(db, home, tk)
	ws := Dir(home, tk.Key)
	os.WriteFile(filepath.Join(ws, "STATE.md"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(ws, "notes"), 0o755)
	os.MkdirAll(filepath.Join(ws, "attachments"), 0o755)
	os.WriteFile(filepath.Join(ws, "attachments", "1-a.png"), []byte("png"), 0o644)
	if err := Remove(db, home, got, false); err != nil {
		t.Fatal(err)
	}
	left, _ := os.ReadDir(ws)
	if len(left) != 1 || left[0].Name() != "attachments" {
		t.Fatalf("left %v, want only attachments", left)
	}
}

func TestAddDirs(t *testing.T) {
	p := "/w/K-1/b"
	tk := store.Task{Key: "K-1", Repos: []store.TaskRepo{{IsPrimary: true}, {WorktreePath: &p}}}
	if got := AddDirs("/h", tk); !reflect.DeepEqual(got, []string{p, "/h/workspaces/K-1"}) {
		t.Fatalf("got %v", got)
	}
}

func TestEnsureRunsSetup(t *testing.T) {
	db, home, tk := setup(t)
	if err := store.SetRepoSetupScript(db, "a", `[ -f marker ] || { touch marker; echo first try failed; exit 3; }; echo ok "$CONVEYOR_REPO"`); err != nil {
		t.Fatal(err)
	}
	if _, err := Ensure(db, home, tk); err == nil || !strings.Contains(err.Error(), "first try failed") {
		t.Fatalf("want setup failure, got %v", err)
	}
	tk, _ = store.GetTaskByKey(db, tk.Key)
	if tk.Repos[0].WorktreePath != nil {
		t.Fatal("worktree path persisted despite failed setup")
	}
	got, err := Ensure(db, home, tk) // adopts the existing worktree and reruns setup
	if err != nil {
		t.Fatal(err)
	}
	log, _ := os.ReadFile(filepath.Join(Dir(home, tk.Key), "setup-a.log"))
	if PrimaryPath(got) == "" || strings.TrimSpace(string(log)) != "ok a" {
		t.Fatalf("path %q log %q", PrimaryPath(got), log)
	}
}
