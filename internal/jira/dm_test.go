package jira

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/JayaSuryaOolio/conveyor/internal/brief"
	"github.com/JayaSuryaOolio/conveyor/internal/core"
	"github.com/JayaSuryaOolio/conveyor/internal/store"
	"github.com/JayaSuryaOolio/conveyor/internal/workspace"
)

// AC1: a card in the Jira DM becomes one repo-less todo triage task, deduped by key, and the
// cursor moves on; the task's brief renders without a repo.
func TestDMTick(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := &core.Service{DB: db, Home: t.TempDir()}
	store.SetSetting(db, "jira_dm_channel", "D1")
	store.SetSetting(db, "slack_user_token", "xoxp-1")
	now := time.Unix(1700000000, 0)

	msgs := []map[string]any{
		{"ts": "1700000100.000001", "attachments": []any{map[string]any{"text": "<https://x.atlassian.net/browse/ACC-7|ACC-7> assigned to you"}}},
		{"ts": "1700000100.000002", "text": "<https://x.atlassian.net/browse/ACC-7|ACC-7> commented"}, // same card again
		{"ts": "1700000100.000003", "client_msg_id": "x", "text": "/browse/HUM-1"},                    // typed by the owner
		{"ts": "1699999900.000000", "text": "/browse/OLD-1"},                                          // before the cursor
	}
	old := dmHistory
	t.Cleanup(func() { dmHistory = old })
	dmHistory = func(token, channel, oldest string) ([]map[string]any, error) { return msgs, nil }
	if err := DMTick(context.Background(), svc, now); err != nil { // first tick only sets the cursor
		t.Fatal(err)
	}
	if _, err := store.TaskByExternalKey(db, "ACC-7"); err == nil {
		t.Fatal("history before the first tick was imported")
	}
	if err := DMTick(context.Background(), svc, now); err != nil {
		t.Fatal(err)
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM tasks`).Scan(&n)
	tk, err := store.TaskByExternalKey(db, "ACC-7")
	if err != nil || n != 1 || tk.Status != store.StatusTodo || len(tk.Repos) != 0 || !slices.Contains(tk.Labels, store.LabelNoPR) {
		t.Fatalf("n=%d %v %+v", n, err, tk)
	}
	if c := store.GetSetting(db, "jira_dm_cursor"); c != "1700000100.000002" {
		t.Fatalf("cursor %q", c)
	}
	if _, err := workspace.Ensure(db, svc.Home, tk); err != nil {
		t.Fatal(err)
	}
	if _, err := brief.Render(db, svc.Home, tk); err != nil {
		t.Fatal(err)
	}
}
