package chat

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/JayaSuryaOolio/conveyor/internal/core"
	"github.com/JayaSuryaOolio/conveyor/internal/store"
)

type fake struct{ got []Msg }

func (f *fake) Ready() bool                                   { return true }
func (f *fake) Send(m Msg) error                              { f.got = append(f.got, m); return nil }
func (f *fake) Listen(context.Context, func(In) string) error { return nil }

func TestNotifyHonoursStatusesAndToggle(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo, _ := store.AddRepo(db, store.Repo{Name: "a", Path: "/x/a", DefaultBranch: "main"})
	tk, err := store.CreateTask(db, store.Task{Title: "t", Status: store.StatusRunning}, []store.TaskRepo{{RepoID: repo.ID, IsPrimary: true, Branch: "t"}})
	if err != nil {
		t.Fatal(err)
	}
	b := &bridge{&core.Service{DB: db}, t.Logf}
	f := &fake{}
	b.notify(f) // first call sets the cursor to "now"

	store.SetSetting(db, "chat_statuses", "needs_you")
	store.UpdateTaskStatus(db, tk.ID, store.StatusNeedsYou, store.ActorSystem)
	store.UpdateTaskStatus(db, tk.ID, store.StatusTodo, store.ActorHuman)
	store.UpdateTaskStatus(db, tk.ID, store.StatusRunning, store.ActorSystem)
	store.UpdateTaskStatus(db, tk.ID, store.StatusReview, store.ActorSystem)   // filtered out
	store.UpdateTaskStatus(db, tk.ID, store.StatusRunning, store.ActorSystem)  // first needs_you is now stale
	store.UpdateTaskStatus(db, tk.ID, store.StatusNeedsYou, store.ActorSystem) // current: sent
	b.notify(f)
	if len(f.got) != 1 || f.got[0].Status != "needs_you" {
		t.Fatalf("want one needs_you msg, got %+v", f.got)
	}

	b.notify(nil) // disabled: skip, and never replay on re-enable
	store.UpdateTaskStatus(db, tk.ID, store.StatusNeedsYou, store.ActorSystem)
	b.notify(nil)
	b.notify(f)
	if len(f.got) != 1 {
		t.Fatalf("replayed while disabled: %+v", f.got)
	}
}

type failing struct{ n int }

func (f *failing) Ready() bool                                   { return true }
func (f *failing) Send(Msg) error                                { f.n++; return errors.New("invalid_blocks") }
func (f *failing) Listen(context.Context, func(In) string) error { return nil }

// A send that keeps failing holds the cursor only until the event is maxRetry old (CV-98).
func TestNotifyDropsEventFailingPastMaxRetry(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo, _ := store.AddRepo(db, store.Repo{Name: "a", Path: "/x/a", DefaultBranch: "main"})
	tk, _ := store.CreateTask(db, store.Task{Title: "t", Status: store.StatusRunning}, []store.TaskRepo{{RepoID: repo.ID, IsPrimary: true, Branch: "t"}})
	b := &bridge{&core.Service{DB: db}, t.Logf}
	f := &failing{}
	b.notify(f)
	store.SetSetting(db, "chat_statuses", "review")
	store.UpdateTaskStatus(db, tk.ID, store.StatusReview, store.ActorSystem)
	b.notify(f)
	b.notify(f)
	if f.n != 2 || store.GetSetting(db, cursorKey) == strconv.FormatInt(maxEvent(db), 10) {
		t.Fatalf("fresh failure should retry and hold the cursor: sends=%d", f.n)
	}
	db.Exec(`UPDATE events SET created_at=? WHERE kind='status_changed'`, time.Now().Add(-2*maxRetry).UTC().Format(time.RFC3339))
	b.notify(f)
	if got := store.GetSetting(db, cursorKey); got != strconv.FormatInt(maxEvent(db), 10) {
		t.Fatalf("old failing event should be dropped, cursor=%s", got)
	}
}

func TestHelpCommand(t *testing.T) {
	b := &bridge{}
	for _, in := range []string{"help", "?", "bogus"} {
		if b.command(in) != Help {
			t.Fatalf("%q did not return help", in)
		}
	}
}

func TestShowCommand(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo, _ := store.AddRepo(db, store.Repo{Name: "a", Path: "/x/a", DefaultBranch: "main"})
	tk, _ := store.CreateTask(db, store.Task{Title: "hello", Status: store.StatusTodo}, []store.TaskRepo{{RepoID: repo.ID, IsPrimary: true, Branch: "t"}})
	b := &bridge{&core.Service{DB: db}, t.Logf}
	for _, in := range []string{"show " + tk.Key, tk.Key} {
		if got := b.command(in); !strings.Contains(got, "hello") || !strings.Contains(got, "a (") {
			t.Fatalf("%q: %s", in, got)
		}
	}
}

func TestMoveAcceptsTo(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo, _ := store.AddRepo(db, store.Repo{Name: "a", Path: "/x/a", DefaultBranch: "main"})
	tk, _ := store.CreateTask(db, store.Task{Title: "hello", Status: store.StatusReview}, []store.TaskRepo{{RepoID: repo.ID, IsPrimary: true, Branch: "t"}})
	b := &bridge{&core.Service{DB: db}, t.Logf}
	if got := b.command("move " + tk.Key + " to done"); strings.Contains(got, "warning") {
		t.Fatal(got)
	}
	if got, _ := store.GetTaskByKey(db, tk.Key); got.Status != store.StatusDone {
		t.Fatalf("status %s", got.Status)
	}
}

func TestRetryDelayBacksOffAndCaps(t *testing.T) {
	for fails, want := range map[int]time.Duration{0: 5 * time.Second, 1: 5 * time.Second, 2: 10 * time.Second, 7: 320 * time.Second, 8: 10 * time.Minute, 1000: 10 * time.Minute} {
		if got := retryDelay(fails); got != want {
			t.Fatalf("fails=%d: got %v want %v", fails, got, want)
		}
	}
}

func TestNewTaskFromForward(t *testing.T) {
	home := t.TempDir()
	db, err := store.Open(filepath.Join(home, "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store.AddRepo(db, store.Repo{Name: "a", Path: "/x/a", DefaultBranch: "main"})
	b := &bridge{&core.Service{DB: db, Home: home}, t.Logf}
	png := []byte("\x89PNG\r\n\x1a\n")
	fwd := func() (string, []File) { return "> it crashes\n\n— Bob", []File{{"shot.png", png}} }
	if r := b.handle(In{Text: "new repo:a fix this crash", Fwd: fwd}); !strings.HasPrefix(r, "created ") {
		t.Fatal(r)
	}
	store.AddRepo(db, store.Repo{Name: "b", Path: "/x/b", DefaultBranch: "main"})
	if r := b.handle(In{Text: "new repo:zzz fix it"}); !strings.HasPrefix(r, "No repo zzz (repos: a, b)") {
		t.Fatalf("unknown repo: %s", r)
	}
	// no repo: word, even when a repo's name is the first word: a repo-less task, started, with the playbook and the forward
	r := b.handle(In{Text: "new fix it", Fwd: fwd})
	if !strings.HasPrefix(r, "created ") || !strings.Contains(r, "no repo:NAME given") {
		t.Fatalf("no repo named: %s", r)
	}
	nr, err := store.GetTaskByKey(db, strings.Fields(r)[1])
	if err != nil || len(nr.Repos) != 0 || nr.Status != store.StatusTodo || !strings.HasPrefix(nr.Description, routePlaybook+"fix it") || !strings.Contains(nr.Description, "> it crashes") {
		t.Fatalf("repo-less task: %+v %v", nr, err)
	}
	if ls, _ := store.TaskLabels(db, nr.ID); !slices.Contains(ls, store.LabelNoPR) || !slices.Contains(ls, "approach_discussed") {
		t.Fatalf("labels: %v", ls)
	}
	if r := b.handle(In{Text: "new repo:b", Fwd: fwd}); !strings.HasPrefix(r, "created ") {
		t.Fatal(r)
	}
	// phone keyboards: capitalised "New", repo in other case, smart quotes
	if r := b.handle(In{Text: "New Repo:B “bump sdk”"}); !strings.HasPrefix(r, "created ") || !strings.Contains(r, " bump sdk (") {
		t.Fatal(r)
	}
	// "/conveyor" typed as a forward's comment, where Slack doesn't run slash commands
	if r := b.handle(In{Text: "/conveyor new repo:b “bump sdk”"}); !strings.HasPrefix(r, "created ") {
		t.Fatal(r)
	}
	ts, _ := store.ListTasks(db)
	if len(ts) != 5 {
		t.Fatalf("want 5 tasks, got %d", len(ts))
	}
	for _, tk := range ts {
		if tk.Title == "bump sdk" {
			if len(tk.Repos) == 0 || tk.Repos[0].RepoName != "b" {
				t.Fatalf("repo %v", tk.Repos)
			}
			continue
		}
		if !strings.Contains(tk.Description, "> it crashes") || !strings.Contains(tk.Description, "![shot.png]("+home) {
			t.Fatalf("description lacks quote or image:\n%s", tk.Description)
		}
	}
	has := func(title string) bool {
		return slices.ContainsFunc(ts, func(tk store.Task) bool { return tk.Title == title })
	}
	if !has("fix this crash") {
		t.Fatalf("no task titled fix this crash")
	}
	if !has("it crashes") {
		t.Fatal("empty comment should take the title from the forward")
	}
}

func TestThreadCmd(t *testing.T) {
	for in, want := range map[string]string{
		"move done":        "move CV-1 done",
		"Move to Done":     "move CV-1 done",
		"move CV-2 todo":   "move CV-2 todo",
		"show":             "show CV-1",
		"list":             "list",
		"move on please":   "",
		"move on":          "",
		"show me the diff": "",
		"use the v2 API":   "",
	} {
		if got := threadCmd("CV-1", in); got != want {
			t.Errorf("threadCmd(%q) = %q, want %q", in, got, want)
		}
	}
}

func maxEvent(db *sql.DB) int64 {
	n, _ := store.MaxEventID(db)
	return n
}

func TestListShowsPRAndRunAndKeyFirst(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo, _ := store.AddRepo(db, store.Repo{Name: "a", Path: "/x/a", DefaultBranch: "main"})
	tk, _ := store.CreateTask(db, store.Task{Title: "hello", Status: store.StatusReview}, []store.TaskRepo{{RepoID: repo.ID, IsPrimary: true, Branch: "t"}})
	db.Exec(`UPDATE task_repos SET pr_url='https://github.com/o/a/pull/42' WHERE task_id=?`, tk.ID)
	b := &bridge{&core.Service{DB: db}, t.Logf}
	if got := b.command("list"); !strings.Contains(got, "<https://github.com/o/a/pull/42|#42>") {
		t.Fatalf("list: %s", got)
	}
	if got := b.command(tk.Key + " run nope:x"); !strings.Contains(got, "no app nope") {
		t.Fatalf("run: %s", got)
	}
	if got := b.command("run list"); !strings.Contains(got, "conveyor:check-pr") {
		t.Fatalf("run list: %s", got)
	}
	if got := b.command(tk.Key + " move done"); strings.Contains(got, "warning") {
		t.Fatal(got)
	}
	if got := threadCmd("CV-1", "run graft:open"); got != "run CV-1 graft:open" {
		t.Fatalf("threadCmd: %q", got)
	}
}

func TestMuteSkipsNotifyWithoutReplay(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo, _ := store.AddRepo(db, store.Repo{Name: "a", Path: "/x/a", DefaultBranch: "main"})
	tk, _ := store.CreateTask(db, store.Task{Title: "t", Status: store.StatusRunning, Description: "why"}, []store.TaskRepo{{RepoID: repo.ID, IsPrimary: true, Branch: "t"}})
	b := &bridge{&core.Service{DB: db}, t.Logf}
	f := &fake{}
	b.notify(f)
	store.SetSetting(db, "chat_statuses", "needs_you")
	if out := b.command("mute"); !strings.Contains(out, "muted") || !b.board().Muted {
		t.Fatalf("mute: %q", out)
	}
	store.UpdateTaskStatus(db, tk.ID, store.StatusNeedsYou, store.ActorSystem)
	b.notify(f)
	b.command("unmute")
	b.notify(f)
	if len(f.got) != 0 {
		t.Fatalf("sent while muted or replayed after: %+v", f.got)
	}
	if bd := b.board(); len(bd.Rows) != 1 || bd.Rows[0].Key != tk.Key || len(bd.Repos) != 1 || bd.Muted {
		t.Fatalf("board %+v", bd)
	}
	d, err := b.detail(strings.ToLower(tk.Key))
	if err != nil || d.Description != "why" || d.LastRun != "" {
		t.Fatalf("detail %+v %v", d, err)
	}
	if _, err := b.detail("nope"); err == nil {
		t.Fatal("bad key accepted")
	}
	if _, err := b.detail("ZZ-999"); err == nil {
		t.Fatal("missing task accepted")
	}
}

type alerter struct {
	fake
	alerts []string
}

func (a *alerter) Alert(s string) error { a.alerts = append(a.alerts, s); return nil }

func TestAlertAutomationsDedupes(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b := &bridge{&core.Service{DB: db}, t.Logf}
	_, err = store.CreateAutomation(db, store.Automation{Name: "x", Schedule: "@daily", ActionKind: "comment", ActionArg: "{}", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	a := &alerter{}
	set := func(r string) {
		au, _ := store.GetAutomation(db, "x")
		au.LastResult = &r
		store.UpdateAutomation(db, au)
		b.alertAutomations(a)
	}
	set("error: boom")
	set("error: boom") // same: quiet
	if len(a.alerts) != 1 || !strings.Contains(a.alerts[0], "x failed: boom") {
		t.Fatalf("first: %q", a.alerts)
	}
	set("error: bang") // changed
	set("ok")          // cleared
	set("error: bang") // fails again
	if len(a.alerts) != 3 {
		t.Fatalf("want 3 alerts, got %q", a.alerts)
	}
	store.SetSetting(db, mutedKey, "on")
	set("error: other")
	if len(a.alerts) != 3 {
		t.Fatalf("sent while muted: %q", a.alerts)
	}
	b.alertAutomations(&fake{}) // transport without Alert: no panic
}

func TestListFilters(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a, _ := store.AddRepo(db, store.Repo{Name: "Accounts", Path: "/x/a", DefaultBranch: "main"})
	o, _ := store.AddRepo(db, store.Repo{Name: "Other", Path: "/x/o", DefaultBranch: "main"})
	mk := func(title string, st store.Status, r store.Repo, parent *int64, upd string) store.Task {
		tk, err := store.CreateTask(db, store.Task{Title: title, Status: st, ParentID: parent}, []store.TaskRepo{{RepoID: r.ID, IsPrimary: true, Branch: "t"}})
		if err != nil {
			t.Fatal(err)
		}
		db.Exec(`UPDATE tasks SET updated_at=? WHERE id=?`, upd, tk.ID)
		return tk
	}
	p := mk("parent", store.StatusNeedsYou, a, nil, "2026-01-01T00:00:00Z")
	mk("old-run", store.StatusRunning, a, &p.ID, "2026-01-02T00:00:00Z")
	mk("new-run", store.StatusRunning, a, &p.ID, "2026-01-03T00:00:00Z")
	mk("other-run", store.StatusRunning, o, nil, "2026-01-04T00:00:00Z")
	b := &bridge{&core.Service{DB: db}, t.Logf}

	got := b.command("list status=running repo=accounts parent=" + p.Key + " recent")
	if strings.Contains(got, "other-run") || strings.Contains(got, "parent —") || strings.Index(got, "new-run") > strings.Index(got, "old-run") || !strings.Contains(got, "old-run") {
		t.Fatalf("filtered list: %s", got)
	}
	if got := b.command("list"); !strings.Contains(got, "parent") || strings.Contains(got, "run") && strings.Contains(got, "new-run") {
		t.Fatalf("bare list keeps needs_you+review: %s", got)
	}
	if got := b.command("list status=running limit=1"); strings.Count(got, "\n") != 0 || !strings.Contains(got, "other-run") {
		t.Fatalf("limit: %s", got)
	}
	if got := b.command("list repo=nope"); got != "No tasks match." {
		t.Fatalf("none: %s", got)
	}
	for _, bad := range []string{"list status=bogus", "list limit=x", "list foo"} {
		if got := b.command(bad); !strings.HasPrefix(got, "warning:") {
			t.Fatalf("%s: %s", bad, got)
		}
	}
	if rows := b.board().Rows; len(rows) != 4 || rows[0].Title != "other-run" {
		t.Fatalf("board not recent-first: %+v", rows)
	}
}
