package transcript

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackgroundPendingAgent(t *testing.T) {
	const (
		prompt = `{"type":"user","timestamp":"2026-01-01T10:00:00Z","message":{"content":"go"}}` + "\n"
		use    = `{"type":"assistant","timestamp":"2026-01-01T10:00:01Z","message":{"content":[{"type":"tool_use","id":"t1","name":"Agent","input":{}}]}}` + "\n"
		async  = `{"type":"user","timestamp":"2026-01-01T10:00:02Z","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"Async agent launched successfully."}]}]}}` + "\n"
		sync   = `{"type":"user","timestamp":"2026-01-01T10:00:02Z","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"review: looks fine"}]}}` + "\n"
		notif  = `{"type":"user","timestamp":"2026-01-01T10:05:00Z","message":{"content":"<task-notification>done</task-notification>"}}` + "\n"
		quote  = `{"type":"user","timestamp":"2026-01-01T10:00:02Z","message":{"content":[{"type":"tool_result","tool_use_id":"t9","content":"grep: \"Async agent launched\" in file"}]}}` + "\n"
		amsg   = `{"type":"user","timestamp":"2026-01-01T10:05:00Z","message":{"content":"Another session sent:\n<agent-message from=\"a1\">report</agent-message>"}}` + "\n"
	)
	now := time.Date(2026, 1, 1, 10, 10, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		body string
		now  time.Time
		want bool
	}{
		"async agent pending":     {prompt + use + async, now, true},
		"closed by notification":  {prompt + use + async + notif, now, false},
		"closed by agent-message": {prompt + use + async + amsg, now, false},
		"sync agent":              {prompt + use + sync, now, false},
		"phrase quoted in output": {prompt + quote, now, false},
		"stale":                   {prompt + use + async, now.Add(3 * time.Hour), false},
	} {
		p := filepath.Join(t.TempDir(), "t.jsonl")
		if err := os.WriteFile(p, []byte(c.body), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := BackgroundPending(p, "go", c.now)
		if err != nil || got != c.want {
			t.Errorf("%s: got %v, %v want %v", name, got, err, c.want)
		}
	}
}
