// Package workspace manages a task's workspace folder: one git worktree per repo.
package workspace

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/JayaSuryaOolio/conveyor/internal/store"
)

// ErrDirty is returned by Remove when a worktree has uncommitted changes.
var ErrDirty = errors.New("workspace has uncommitted changes")

// Dir returns <home>/workspaces/<KEY>.
func Dir(home, key string) string { return filepath.Join(home, "workspaces", key) }

// LearningsFile is <home>/repos/<repo>/LEARNINGS.md: a repo's accepted learnings, kept out of the repo itself.
func LearningsFile(home, repo string) string {
	return filepath.Join(home, "repos", repo, "LEARNINGS.md")
}

// Git runs git -C dir args and returns trimmed stdout; a failure carries git's stderr.
func Git(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	s := strings.TrimSpace(string(out))
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return s, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(ee.Stderr)))
		}
		return s, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return s, nil
}

func commonDir(dir string) string {
	out, err := Git(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return ""
	}
	return realPath(out)
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// Ensure creates <home>/workspaces/<KEY>/ and, for every task repo without a worktree_path,
// adds a worktree <ws>/<repo.name> on the task branch (see docs/tasks/003-workspace.md)
// and runs the repo's setup script in it. Idempotent. Persists worktree_path via
// store.UpdateTaskRepo only after setup succeeds, so a failed setup reruns next time.
func Ensure(db *sql.DB, home string, task store.Task) (store.Task, error) {
	ws := Dir(home, task.Key)
	if err := os.MkdirAll(ws, 0o755); err != nil {
		return task, fmt.Errorf("create workspace dir: %w", err)
	}
	task.Repos = append([]store.TaskRepo(nil), task.Repos...)
	for i := range task.Repos {
		tr := &task.Repos[i]
		if tr.WorktreePath != nil {
			continue
		}
		repo, err := store.GetRepoByName(db, tr.RepoName)
		if err != nil {
			return task, fmt.Errorf("repo %s: %w", tr.RepoName, err)
		}
		path := filepath.Join(ws, repo.Name)
		if _, err := os.Stat(path); err == nil {
			if err := checkAdoptable(repo, tr.Branch, path); err != nil {
				return task, err
			}
		} else if err := addWorktree(repo, tr.Branch, path); err != nil {
			return task, err
		}
		if err := runSetup(ws, repo, path); err != nil {
			return task, err
		}
		tr.WorktreePath = &path
		if err := store.UpdateTaskRepo(db, *tr); err != nil {
			return task, err
		}
	}
	return task, nil
}

// SetupTimeout bounds a repo setup script.
var SetupTimeout = 10 * time.Minute

// runSetup runs repo.SetupScript with bash in the worktree, stdin closed, output to
// <ws>/setup-<repo>.log. A failure returns the log's tail.
// ponytail: runs inside the dispatcher tick, so a slow script delays other launches; launch async if that bites.
func runSetup(ws string, repo store.Repo, path string) error {
	if strings.TrimSpace(repo.SetupScript) == "" {
		return nil
	}
	logPath := filepath.Join(ws, "setup-"+repo.Name+".log")
	ctx, cancel := context.WithTimeout(context.Background(), SetupTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-c", repo.SetupScript)
	cmd.Dir = path
	cmd.Env = append(os.Environ(), "CONVEYOR_REPO="+repo.Name, "CONVEYOR_REPO_PATH="+repo.Path)
	out, err := cmd.CombinedOutput()
	os.WriteFile(logPath, out, 0o644)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		err = fmt.Errorf("timed out after %s", SetupTimeout)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
	}
	return fmt.Errorf("setup script for %s failed: %v (log %s):\n%s", repo.Name, err, logPath, strings.Join(lines, "\n"))
}

func checkAdoptable(repo store.Repo, branch, path string) error {
	if commonDir(path) == "" || commonDir(path) != commonDir(repo.Path) {
		return fmt.Errorf("%s exists but is not a worktree of %s", path, repo.Name)
	}
	if b, _ := Git(path, "rev-parse", "--abbrev-ref", "HEAD"); b != branch {
		return fmt.Errorf("%s is on branch %q, want %q", path, b, branch)
	}
	return nil
}

// addWorktree adds the task's worktree at path. A branch that already exists is adopted, wherever it
// lives: a local branch is checked out as is (after freeBranch, when another folder holds it), and a
// branch that exists only on origin is tracked. Only a branch found nowhere is created from the default branch.
func addWorktree(repo store.Repo, branch, path string) error {
	has := func(ref string) bool {
		_, err := Git(repo.Path, "rev-parse", "--verify", "--quiet", ref)
		return err == nil
	}
	if has("refs/heads/" + branch) {
		if err := freeBranch(repo, branch, path); err != nil {
			return err
		}
		_, err := Git(repo.Path, "worktree", "add", path, branch)
		return err
	}
	// Trust origin/<branch> only when this fetch got it: a ref left from an earlier fetch may be a
	// branch origin has since deleted.
	if _, err := Git(repo.Path, "fetch", "origin", branch); err == nil && has("refs/remotes/origin/"+branch) {
		_, err := Git(repo.Path, "worktree", "add", path, "-b", branch, "--track", "origin/"+branch)
		return err
	} else if err != nil && !strings.Contains(err.Error(), "couldn't find remote ref") { // not just "origin lacks it"
		log.Printf("workspace: %v; creating %s from %s", err, branch, repo.DefaultBranch)
	}
	if _, err := Git(repo.Path, "fetch", "origin", repo.DefaultBranch); err != nil {
		log.Printf("workspace: %v", err)
	}
	base := repo.DefaultBranch
	if has("refs/remotes/origin/" + base) {
		base = "origin/" + base
	}
	_, err := Git(repo.Path, "worktree", "add", path, "-b", branch, base)
	return err
}

// freeBranch releases branch when another folder (the repo's root checkout, or a worktree made by hand
// or by another tool) has it checked out, since git allows a branch in one worktree only: that folder
// moves to a new branch <branch>-stale (-stale-2, ... when taken) at the same commit, keeping its uncommitted changes. Another
// task's workspace is never touched.
func freeBranch(repo store.Repo, branch, path string) error {
	Git(repo.Path, "worktree", "prune") // a worktree whose folder was deleted would still hold the branch
	out, err := Git(repo.Path, "worktree", "list", "--porcelain")
	if err != nil {
		return err
	}
	holder := ""
	for _, block := range strings.Split(out, "\n\n") {
		lines := strings.Split(block, "\n")
		for _, l := range lines[1:] {
			if l == "branch refs/heads/"+branch {
				holder = strings.TrimPrefix(lines[0], "worktree ")
			}
		}
	}
	if holder == "" {
		return nil
	}
	workspaces := realPath(filepath.Dir(filepath.Dir(path))) + string(filepath.Separator)
	if strings.HasPrefix(realPath(holder)+string(filepath.Separator), workspaces) {
		return fmt.Errorf("branch %q of %s is checked out in another task's workspace, %s", branch, repo.Name, holder)
	}
	stale := branch + "-stale"
	for n := 2; ; n++ { // an earlier takeover may have left <branch>-stale behind
		if _, err := Git(repo.Path, "rev-parse", "--verify", "--quiet", "refs/heads/"+stale); err != nil {
			break
		}
		stale = fmt.Sprintf("%s-stale-%d", branch, n)
	}
	if _, err := Git(holder, "switch", "-c", stale); err != nil {
		return fmt.Errorf("branch %q of %s is checked out in %s and that folder could not move to %s: %w", branch, repo.Name, holder, stale, err)
	}
	log.Printf("workspace: %s was on %s, moved it to %s", holder, branch, stale)
	return nil
}

// PrimaryPath returns the primary repo's worktree path, or "" if none.
func PrimaryPath(task store.Task) string {
	for _, r := range task.Repos {
		if r.IsPrimary && r.WorktreePath != nil {
			return *r.WorktreePath
		}
	}
	return ""
}

// OtherPaths returns the non-primary worktree paths (for --add-dir).
func OtherPaths(task store.Task) []string {
	var out []string
	for _, r := range task.Repos {
		if !r.IsPrimary && r.WorktreePath != nil {
			out = append(out, *r.WorktreePath)
		}
	}
	return out
}

// AddDirs returns the --add-dir list for a task's sessions: the other worktrees and the task's
// workspace dir, so Write/Edit can reach BRIEF.md's folder (STATE.md, approach.html).
func AddDirs(home string, task store.Task) []string {
	return append(OtherPaths(task), Dir(home, task.Key))
}

// KeyFromCwd returns the task key if cwd is inside <home>/workspaces/<KEY>/..., else "".
func KeyFromCwd(home, cwd string) string {
	rel, err := filepath.Rel(realPath(filepath.Join(home, "workspaces")), realPath(cwd))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return strings.Split(rel, string(filepath.Separator))[0]
}

// Remove runs `git worktree remove` for each worktree, without --force unless force is set.
// Once every worktree is gone, the workspace folder is cleared (BRIEF.md and what agents wrote there)
// except attachments/, which the thread's images link to. Dirty worktrees return ErrDirty.
func Remove(db *sql.DB, home string, task store.Task, force bool) error {
	if !force { // check all first so a dirty repo doesn't leave a half-removed workspace
		for _, tr := range task.Repos {
			if tr.WorktreePath == nil {
				continue
			}
			if _, err := os.Stat(*tr.WorktreePath); err != nil {
				continue
			}
			out, err := Git(*tr.WorktreePath, "status", "--porcelain")
			if err != nil {
				return err
			}
			if out != "" {
				return fmt.Errorf("%s: %w", tr.RepoName, ErrDirty)
			}
		}
	}
	for _, tr := range task.Repos {
		if tr.WorktreePath == nil {
			continue
		}
		if _, err := os.Stat(*tr.WorktreePath); err == nil {
			repo, err := store.GetRepoByName(db, tr.RepoName)
			if err != nil {
				return fmt.Errorf("repo %s: %w", tr.RepoName, err)
			}
			args := []string{"worktree", "remove"}
			if force {
				args = append(args, "--force")
			}
			if _, err := Git(repo.Path, append(args, *tr.WorktreePath)...); err != nil {
				return err
			}
		}
		tr.WorktreePath = nil
		if err := store.UpdateTaskRepo(db, tr); err != nil {
			return err
		}
	}
	ws := Dir(home, task.Key)
	entries, _ := os.ReadDir(ws)
	for _, e := range entries {
		if e.Name() != "attachments" {
			if err := os.RemoveAll(filepath.Join(ws, e.Name())); err != nil {
				return err
			}
		}
	}
	os.Remove(ws) // only succeeds when empty (no attachments)
	return nil
}

// Sync deletes the workspace folder (attachments included) of every soft-deleted task. It reads the
// folder, not the DB, since soft-delete drops task_repos. A folder with a dirty worktree is kept
// whole and counted, so a later Sync retries it.
func Sync(db *sql.DB, home string) (kept int, err error) {
	keys, err := store.DeletedTaskKeys(db)
	if err != nil {
		return 0, err
	}
	for _, key := range keys {
		if err := removeDir(Dir(home, key)); err != nil {
			log.Printf("sync %s: keep workspace: %v", key, err)
			kept++
		}
	}
	return kept, nil
}

// removeDir removes the worktrees under ws (any subfolder holding a .git file), then ws itself.
func removeDir(ws string) error {
	entries, err := os.ReadDir(ws)
	if err != nil {
		return nil // nothing on disk
	}
	var wts []string
	for _, e := range entries {
		p := filepath.Join(ws, e.Name())
		if _, err := os.Stat(filepath.Join(p, ".git")); err != nil {
			continue
		}
		if out, err := Git(p, "status", "--porcelain"); err != nil || out != "" {
			if err == nil {
				err = ErrDirty
			}
			return fmt.Errorf("%s: %w", e.Name(), err)
		}
		wts = append(wts, p)
	}
	for _, p := range wts {
		if cd := commonDir(p); cd != "" {
			if _, err := Git(cd, "worktree", "remove", p); err != nil {
				return err
			}
		}
	}
	return os.RemoveAll(ws)
}
