package ui

import "github.com/JayaSuryaOolio/conveyor/internal/store"

// ChatRun is one run of a repo-less task, a row of the Chats & Runs page.
type ChatRun struct {
	RunID      int64  `json:"run_id"`
	Key        string `json:"key"`
	Title      string `json:"title"`
	TaskStatus string `json:"task_status"`
	Status     string `json:"status"`
	Runner     string `json:"runner"`
	Summary    string `json:"summary"`
	StartedAt  string `json:"started_at"`
	EndedAt    string `json:"ended_at"`
}

// ChatRuns returns the runs of repo-less tasks, newest first.
func (a *App) ChatRuns() ([]ChatRun, error) {
	runs, err := store.RepolessRuns(a.svc.DB)
	if err != nil {
		return nil, err
	}
	tasks, err := store.ListTasks(a.svc.DB)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]store.Task, len(tasks))
	for _, t := range tasks {
		byID[t.ID] = t
	}
	out := make([]ChatRun, 0, len(runs))
	for _, r := range runs {
		t := byID[r.TaskID]
		c := ChatRun{RunID: r.ID, Key: t.Key, Title: t.Title, TaskStatus: string(t.Status), Status: r.Status, Runner: r.Runner, StartedAt: r.StartedAt}
		if r.Summary != nil {
			c.Summary = *r.Summary
		}
		if r.EndedAt != nil {
			c.EndedAt = *r.EndedAt
		}
		out = append(out, c)
	}
	return out, nil
}
