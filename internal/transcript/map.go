package transcript

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Station is one stop on a run map: how often the run went there and how often it failed.
type Station struct {
	Name   string `json:"name"`
	Count  int    `json:"count"`
	Failed int    `json:"failed"`
}

// Step is one tool call on the run's timeline. Ms is the time from the call to its result
// (0 while it has none).
type Step struct {
	Station string `json:"station"`
	Label   string `json:"label"`
	At      string `json:"at"`
	Ms      int64  `json:"ms"`
	Failed  bool   `json:"failed"`
}

// RunMap is what one run did, lot-map style (github.com/alexeyw/lot-map).
type RunMap struct {
	Model    string    `json:"model"`
	Stations []Station `json:"stations"`
	Steps    []Step    `json:"steps"`
}

// Stations, in map order.
var Stations = []string{"You", "Model", "Files", "Shell", "Network", "Agents", "Skills", "Hooks", "Memory"}

// toolStation is the station rule table: a tool name to its station. Bash is sorted by
// bashStation, a file path under memory by memoryPath, mcp__* tools go to Network and any
// other tool to Model (the model's own bookkeeping, such as TodoWrite or ToolSearch).
var toolStation = map[string]string{
	"Read": "Files", "Edit": "Files", "MultiEdit": "Files", "Write": "Files", "NotebookEdit": "Files", "Glob": "Files", "Grep": "Files", "LS": "Files",
	"Bash": "Shell", "BashOutput": "Shell", "KillShell": "Shell", "Monitor": "Shell", "PowerShell": "Shell",
	"WebFetch": "Network", "WebSearch": "Network",
	"Agent": "Agents", "Task": "Agents", "SendMessage": "Agents",
	"Skill":           "Skills",
	"AskUserQuestion": "You",
}

// memoryPath matches Claude Code's memory folder and CLAUDE.md files.
var memoryPath = regexp.MustCompile(`/\.claude/projects/[^/]+/memory/|(^|/)CLAUDE\.md$`)

func stationOf(name string, in map[string]json.RawMessage) string {
	var s string
	if json.Unmarshal(in["file_path"], &s) == nil && memoryPath.MatchString(s) {
		return "Memory"
	}
	if name == "Bash" && json.Unmarshal(in["command"], &s) == nil {
		return bashStation(s)
	}
	if st, ok := toolStation[name]; ok {
		return st
	}
	if strings.HasPrefix(name, "mcp__") {
		return "Network"
	}
	return "Model"
}

// Word sets from lot-map's hooks/classify.ts (MIT, Aleksei Volodin).
var (
	fileWords    = set("cat head tail sed grep rg find ls wc cp mv mkdir touch diff cmp sort uniq cut tr awk tee stat file du tree ln basename dirname realpath jq rm rmdir")
	neutralWords = set("echo printf cd export true false : set pwd sleep which test [ [[ read")
	netWords     = set("curl wget gh ssh scp sftp ftp rsync nc ncat telnet ping dig nslookup nmap http https kubectl argocd aws gcloud az")
	netSubs      = map[string]map[string]bool{
		"git": set("push pull fetch clone ls-remote"), "npm": set("install i ci add update publish view audit"),
		"pnpm": set("install i add update publish dlx"), "yarn": set("install add upgrade publish dlx"),
		"pip": set("install download"), "uv": set("add sync lock publish"), "go": set("get install"),
		"docker": set("pull push login"), "brew": set("install update upgrade fetch"), "cargo": set("install fetch publish update"),
	}
	wrappers = set("sudo env time nohup nice timeout xargs exec command rtk")
	pieceSep = regexp.MustCompile(`&&|\|\||[|;\n]`)
	quoted   = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|'[^']*'`)
)

func set(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}

// bashStation sorts a shell command by the first word of each piece: Network if any piece
// reaches the network, Files if every piece only works on files, else Shell.
// ponytail: first-word heuristic; no here-docs, subshells or containers (classify.ts has them).
func bashStation(cmd string) string {
	files := false
	for _, p := range pieceSep.Split(quoted.ReplaceAllString(cmd, "''"), -1) { // separators inside quotes do not split
		w := strings.Fields(p)
		for len(w) > 0 && (wrappers[w[0]] || strings.Contains(w[0], "=") || strings.HasPrefix(w[0], "-") || w[0] == "(") {
			w = w[1:]
		}
		if len(w) == 0 {
			continue
		}
		name := filepath.Base(w[0])
		var args []string // non-flag words; -C and -c (git, docker) take the word after them
		for i := 1; i < len(w); i++ {
			if w[i] == "-C" || w[i] == "-c" {
				i++
			} else if !strings.HasPrefix(w[i], "-") {
				args = append(args, w[i])
			}
		}
		switch {
		case netWords[name], len(args) > 0 && netSubs[name][args[0]]:
			return "Network"
		case neutralWords[name]:
		case fileWords[name]:
			files = true
		default:
			return "Shell"
		}
	}
	if files {
		return "Files"
	}
	return "Shell"
}

// argOf picks the input field that best summarizes a tool call (toolArgs order).
func argOf(in map[string]json.RawMessage) string {
	for _, k := range toolArgs {
		var s string
		if json.Unmarshal(in[k], &s) == nil && s != "" {
			return s
		}
	}
	return ""
}

// Map builds the run map from the run's entries (after the last user entry equal to
// promptText, as Sum; "" = the whole file). Each tool_use is paired with its tool_result by
// id for the duration and is_error; hook_* attachments count toward Hooks (a hook fails when
// its type names an error or its exit code is not 0, or when a tool result says "hook
// error"). Subagent transcripts are not read.
func Map(path, promptText string) (RunMap, error) {
	f, err := os.Open(path)
	if err != nil {
		return RunMap{}, fmt.Errorf("open transcript: %w", err)
	}
	defer f.Close()
	want := strings.TrimSpace(promptText)
	var m RunMap
	var count map[string]*Station
	var open map[string]int     // tool_use id -> index in m.Steps
	var calls map[string]bool   // assistant message ids seen
	var at map[string]time.Time // tool_use id -> call time
	reset := func() {
		m = RunMap{Steps: []Step{}}
		count, open, calls, at = map[string]*Station{}, map[string]int{}, map[string]bool{}, map[string]time.Time{}
		for _, n := range Stations {
			count[n] = &Station{Name: n}
		}
	}
	reset()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var l struct {
			Type       string `json:"type"`
			Timestamp  string `json:"timestamp"`
			Attachment struct {
				Type     string `json:"type"`
				ExitCode *int   `json:"exitCode"`
			} `json:"attachment"`
			Message struct {
				ID      string          `json:"id"`
				Model   string          `json:"model"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		ts, _ := time.Parse(time.RFC3339Nano, l.Timestamp)
		switch l.Type {
		case "attachment":
			if a := l.Attachment; strings.HasPrefix(a.Type, "hook_") {
				count["Hooks"].Count++
				if strings.Contains(a.Type, "error") || a.ExitCode != nil && *a.ExitCode != 0 {
					count["Hooks"].Failed++
				}
			}
		case "user":
			text := strings.TrimSpace(userText(l.Message.Content))
			if want != "" && text == want {
				reset() // the prompt itself still counts as a You turn below
			}
			if text != "" && !strings.HasPrefix(text, "<") {
				count["You"].Count++
			}
			var blocks []struct {
				Type    string          `json:"type"`
				ID      string          `json:"tool_use_id"`
				IsError bool            `json:"is_error"`
				Content json.RawMessage `json:"content"`
			}
			json.Unmarshal(l.Message.Content, &blocks)
			for _, b := range blocks {
				i, ok := open[b.ID]
				if b.Type != "tool_result" || !ok {
					continue
				}
				delete(open, b.ID)
				s := &m.Steps[i]
				if t := at[b.ID]; !t.IsZero() && !ts.IsZero() {
					s.Ms = ts.Sub(t).Milliseconds()
				}
				if b.IsError {
					s.Failed = true
					count[s.Station].Failed++
					if strings.Contains(userText(b.Content), "hook error") { // a hook refused the call; it writes no attachment
						count["Hooks"].Count++
						count["Hooks"].Failed++
					}
				}
			}
		case "assistant":
			if l.Message.Model != "" && l.Message.Model != "<synthetic>" {
				m.Model = l.Message.Model
			}
			if l.Message.ID == "" || !calls[l.Message.ID] {
				calls[l.Message.ID] = true
				count["Model"].Count++
			}
			var blocks []struct {
				Type  string                     `json:"type"`
				ID    string                     `json:"id"`
				Name  string                     `json:"name"`
				Input map[string]json.RawMessage `json:"input"`
			}
			json.Unmarshal(l.Message.Content, &blocks)
			for _, b := range blocks {
				if b.Type != "tool_use" {
					continue
				}
				st := stationOf(b.Name, b.Input)
				count[st].Count++
				open[b.ID], at[b.ID] = len(m.Steps), ts
				m.Steps = append(m.Steps, Step{Station: st, Label: strings.TrimSuffix(strings.TrimSpace(b.Name+": "+oneLine(argOf(b.Input))), ":"), At: l.Timestamp})
			}
		}
	}
	if err := sc.Err(); err != nil {
		return RunMap{}, fmt.Errorf("read transcript: %w", err)
	}
	for _, n := range Stations {
		m.Stations = append(m.Stations, *count[n])
	}
	return m, nil
}
