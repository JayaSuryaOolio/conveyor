package hook

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/JayaSuryaOolio/conveyor/internal/harness"
	"github.com/JayaSuryaOolio/conveyor/internal/statusblock"
	"github.com/JayaSuryaOolio/conveyor/internal/store"
	"github.com/JayaSuryaOolio/conveyor/internal/transcript"
)

// completionGaps lists what an auto run reporting status done still owes (the checks live in internal/harness).
// prSynced is false when the PR refresh failed, which skips the PR check rather than nag about a PR gh could
// not see. Runs once per stop: a session already continuing from this hook (stop_hook_active) finishes
// whatever it still lacks.
func completionGaps(db *sql.DB, task store.Task, run store.Run, p payload, prSynced bool) ([]string, error) {
	block, _, ok := statusblock.Parse(p.LastAssistantMessage)
	if run.Kind != "auto" || p.StopHookActive {
		return nil, nil
	}
	if !ok { // CV-289: every reply ends with the block (a question is status: needs_you); ask once
		// agy's Stop payload has no stop_hook_active to make the ask once-only, so it is never asked; a run
		// waiting on its own background job is not final yet.
		if run.Runner == "agy" || strings.TrimSpace(p.LastAssistantMessage) == "" || bgPending(p.TranscriptPath, run.Prompt) {
			return nil, nil
		}
		return []string{"the reply has no <conveyor> status block; end with it (status: done|failed|needs_you, summary, state, next, criteria). Asking the human a question or presenting an Approach is status: needs_you"}, nil
	}
	if approachRun(db, task, run) { // nothing else is owed before the human acks; never push for a commit or PR (CV-262)
		return nil, nil
	}
	if block.Status != "done" {
		return nil, nil
	}
	task, err := store.GetTask(db, task.ID) // refreshPR may have just set pr_url
	if err != nil {
		return nil, err
	}
	kind := store.LabelValue(task, store.PrefixKind)
	if slices.Contains(task.Labels, store.LabelNoPR) { // CV-289: throwaway work, no commit or PR owed
		return nil, nil
	}
	if kind == "prototype" || kind == "research" { // their kind rules say open no PR and keep no loop: nothing is owed
		return nil, nil
	}
	def, err := store.RepoMap(db, func(r store.Repo) string { return r.DefaultBranch })
	if err != nil {
		return nil, err
	}
	cmds, err := store.RepoMap(db, func(r store.Repo) string { return r.CheckCommand })
	if err != nil {
		return nil, err
	}
	events, err := store.ListEvents(db, task.ID)
	if err != nil {
		return nil, err
	}
	prev := harness.PrevHeads(events, run.StartedAt)
	f := &harness.Facts{Task: task, Default: def, RunStart: run.StartedAt, Events: events, WantPR: prSynced,
		PrevHeads: prev, WantLoop: len(prev) == 0 && !store.IsEpic(task)} // a later run is a follow-up fix: the brief skips the loop
	for _, tr := range task.Repos {
		if c := strings.TrimSpace(cmds[tr.RepoID]); c != "" {
			f.CheckCmds = append(f.CheckCmds, c)
		}
	}
	if p.TranscriptPath != "" {
		f.Uses, f.UsesErr = transcript.ToolUses(p.TranscriptPath)
	} else {
		f.UsesErr = errors.New("no transcript")
	}
	if f.Stale(harness.MaxAge) {
		f.Refresh()
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	var gaps []string
	for _, g := range harness.Check(f) {
		gaps = append(gaps, g.Msg)
	}
	return gaps, nil
}

// untestedEdit is kept for the hook tests.
var untestedEdit = harness.UntestedEdit

// stopBlock is the Stop hook answer that keeps the session going with the gaps as its next prompt.
func stopBlock(gaps []string) string {
	reason := "Conveyor's completion check found work left before this run can finish:\n- " + strings.Join(gaps, "\n- ") +
		"\nFix these, then end with the status block again. If one cannot be fixed, say why and report status: failed."
	b, _ := json.Marshal(map[string]string{"decision": "block", "reason": reason})
	return string(b)
}
