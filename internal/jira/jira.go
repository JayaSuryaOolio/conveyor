// Package jira imports Jira issues as backlog tasks through the twg CLI.
package jira

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/JayaSuryaOolio/conveyor/internal/core"
	"github.com/JayaSuryaOolio/conveyor/internal/store"
)

type issue struct {
	Key         string          `json:"key"`
	URL         string          `json:"url"` // browse URL, from twg
	Summary     string          `json:"summary"`
	Labels      []string        `json:"labels"`
	Description json.RawMessage `json:"description"`
}

// adfText flattens an Atlassian Document Format node (or a plain string) to text.
func adfText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n struct {
		Type    string            `json:"type"`
		Text    string            `json:"text"`
		Content []json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &n) != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(n.Text)
	for _, c := range n.Content {
		b.WriteString(adfText(c))
	}
	switch n.Type {
	case "paragraph", "heading", "listItem", "codeBlock", "blockquote":
		b.WriteString("\n")
	case "hardBreak":
		b.WriteString("\n")
	}
	return b.String()
}

// twg runs `twg --mode user -o json <args>` and returns stdout; a missing or unauthenticated twg gets a clear error.
// User mode (not TWG_AGENT_DEFAULTS=1) is deliberate: agent mode summarises and writes the full JSON to a temp file.
func twg(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "twg", append([]string{"--mode", "user", "-o", "json"}, args...)...)
	cmd.Env = slices.DeleteFunc(os.Environ(), func(e string) bool { return strings.HasPrefix(e, "TWG_AGENT_DEFAULTS=") })
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		switch {
		case errors.Is(err, exec.ErrNotFound):
			return nil, errors.New("twg not found on PATH: install it and run `twg login`")
		case errors.As(err, &ee):
			return nil, fmt.Errorf("twg failed (not authenticated? run `twg login`): %w: %s", err, strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("twg: %w", err)
	}
	return out, nil
}

// search runs `twg jira workitem query` for jql, following nextCursor, and returns the issues with the given fields.
func search(ctx context.Context, jql, fields string) ([]issue, error) {
	var all []issue
	after := ""
	for {
		args := []string{"jira", "workitem", "query", "--jql", jql, "--fields", fields, "--limit", "100"}
		if after != "" {
			args = append(args, "--after", after)
		}
		out, err := twg(ctx, args...)
		if err != nil {
			return nil, err
		}
		var r struct {
			Data struct {
				Issues []issue `json:"issues"`
			} `json:"data"`
			PageInfo struct {
				HasNextPage bool   `json:"hasNextPage"`
				NextCursor  string `json:"nextCursor"`
			} `json:"pageInfo"`
		}
		if err := json.Unmarshal(out, &r); err != nil {
			return nil, fmt.Errorf("parse twg output: %w", err)
		}
		all = append(all, r.Data.Issues...)
		if !r.PageInfo.HasNextPage || r.PageInfo.NextCursor == "" || r.PageInfo.NextCursor == after {
			return all, nil
		}
		after = r.PageInfo.NextCursor
	}
}

// browseURL is <jira_base_url>/browse/KEY when that setting is set, else the issue's URL from twg.
func browseURL(svc *core.Service, is issue) string {
	if base := strings.TrimRight(store.GetSetting(svc.DB, "jira_base_url"), "/"); base != "" {
		return base + "/browse/" + is.Key
	}
	return is.URL
}

// Import runs `twg jira workitem query` for jql and creates a backlog task in
// repo for each issue whose key is not yet an external_key. It returns the new task keys.
// The task URL is <jira_base_url>/browse/KEY when that setting is set, else the issue's URL from twg.
func Import(ctx context.Context, svc *core.Service, jql, repo string) ([]string, error) {
	issues, err := search(ctx, jql, "key,summary,description")
	if err != nil {
		return nil, err
	}
	var created []string
	for _, is := range issues {
		_, err := store.TaskByExternalKey(svc.DB, is.Key)
		if err == nil {
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return created, fmt.Errorf("check %s: %w", is.Key, err)
		}
		t, err := svc.CreateTask(core.NewTaskInput{
			Title: is.Summary, Description: strings.TrimSpace(adfText(is.Description)), Repos: []string{repo},
			Source: "jira", CreatedBy: "jira", ExternalKey: is.Key, ExternalURL: browseURL(svc, is),
		})
		if err != nil {
			return created, fmt.Errorf("import %s: %w", is.Key, err)
		}
		created = append(created, t.Key)
	}
	return created, nil
}
