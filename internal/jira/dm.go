package jira

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"time"

	"github.com/JayaSuryaOolio/conveyor/internal/core"
	"github.com/JayaSuryaOolio/conveyor/internal/slack"
	"github.com/JayaSuryaOolio/conveyor/internal/store"
)

// dmHistory reads the Jira DM (a var so tests can fake Slack).
var dmHistory = slack.History

// browseRe finds a card in a Jira Cloud app message: its link, wherever Slack put it (text, attachment or block).
// ponytail: only /browse/KEY links count; a card the app sent without one is missed.
var browseRe = regexp.MustCompile(`/browse/([A-Z][A-Z0-9]+-[0-9]+)`)

// triagePlaybook is the description of every triage task: what the agent does, and where it stops.
const triagePlaybook = `Triage Jira card %[1]s, which the Jira Cloud app just DMed the owner about. This task has no repo.

1. Read the card: ` + "`TWG_AGENT_DEFAULTS=1 twg -o json jira workitem get %[1]s`" + `. If it is not assigned to the owner (a mention, a comment, a status change on someone else's card), say so in one line and finish with status: done.
2. Fetch org context fresh, never from memory: ` + "`twg`" + ` people and teams, ` + "`gh api orgs/oolio-group/teams`" + `, recent activity of the repos involved. The owner is on the Accounts team: accounts and events repos, everything on oolio.dev, roles and permissions, the office.oolio.dev iframes.
3. Decide one of: **mine** (simple reply, or real work), **redirect** to another team (name the team and why), or **reply** (the card only needs an answer).
4. Write the proposal: your decision, the evidence in two or three lines, and the exact action (the comment text, the reassignment target, or the repo task you would create and its description).
5. Stop. End your reply with the proposal and a status block saying status: needs_you: the task waits in needs_you while the bot sends your proposal to the owner.
6. Execute only after the owner approves in a later comment: post the twg comment, reassign, or create the repo task with ` + "`conveyor task new --repo ...`" + `. Never act before approval. Out of scope: oolio-mcp.`

// DMTick turns each new card in the Jira DM (setting jira_dm_channel) into a repo-less triage task, once
// per Jira key. It needs slack_user_token: the bot cannot read your DM with another app. The cursor
// (jira_dm_cursor) moves past a message only after its task exists, so a failure retries next tick.
func DMTick(ctx context.Context, svc *core.Service, now time.Time) error {
	ch, tok := store.GetSetting(svc.DB, "jira_dm_channel"), store.GetSetting(svc.DB, "slack_user_token")
	if ch == "" || tok == "" {
		return nil
	}
	cur := store.GetSetting(svc.DB, "jira_dm_cursor")
	if cur == "" { // first look: start from now, not from the whole history
		return store.SetSetting(svc.DB, "jira_dm_cursor", fmt.Sprintf("%d.000000", now.Unix()))
	}
	msgs, err := dmHistory(tok, ch, cur)
	if err != nil {
		return err
	}
	ts := func(m map[string]any) string { s, _ := m["ts"].(string); return s }
	sort.Slice(msgs, func(i, j int) bool { return ts(msgs[i]) < ts(msgs[j]) }) // oldest first
	for _, m := range msgs {
		if ts(m) <= cur {
			continue
		}
		if m["client_msg_id"] != nil { // your own message (a pasted link), not the app's
			continue
		}
		raw, _ := json.Marshal(m)
		for _, k := range browseRe.FindAllSubmatch(raw, -1) {
			if err := triage(svc, string(k[1])); err != nil {
				return err
			}
		}
		if err := store.SetSetting(svc.DB, "jira_dm_cursor", ts(m)); err != nil {
			return err
		}
	}
	return nil
}

// triage creates the triage task for key unless one exists (any task with that external key).
// It is made in backlog, labelled, then moved to todo, so the dispatcher never sees it unlabelled.
// A jira-dm task left in backlog by a failure half way is finished here on the next tick.
func triage(svc *core.Service, key string) error {
	t, err := store.TaskByExternalKey(svc.DB, key)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		t, err = svc.CreateTask(core.NewTaskInput{
			Title: "Triage " + key, Description: fmt.Sprintf(triagePlaybook, key), NoRepo: true,
			Source: "jira-dm", CreatedBy: "jira", ExternalKey: key, ExternalURL: browseURL(svc, issue{Key: key}),
		})
		if err != nil {
			return fmt.Errorf("triage %s: %w", key, err)
		}
	case err != nil:
		return err
	case t.Source != "jira-dm" || t.Status != store.StatusBacklog:
		return nil
	}
	for _, l := range []string{store.LabelNoPR, "approach_discussed"} { // no repo, so no PR; the playbook is the approach
		if err := store.AddLabel(svc.DB, t.ID, l); err != nil {
			return err
		}
	}
	return svc.Move(t.Key, store.StatusTodo, false)
}
