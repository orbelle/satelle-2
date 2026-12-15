package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/orbelle/satelle/v2/internal/hostfs"
)

var errAgentStopped = errors.New("agent stopped; report to the host")

type fileInput struct {
	Path     string `json:"path"`
	FilePath string `json:"file_path"`
}

// Provider envelopes are intentionally separate from the trusted binding.
// No actor, station, lease or workflow field comes from the event.
type agentEvent struct {
	Phase       string    `json:"hook_event_name"`
	Cwd         string    `json:"cwd"`
	ClaudeID    string    `json:"session_id"`
	ClaudeTool  string    `json:"tool_name"`
	ClaudeInput fileInput `json:"tool_input"`
	GrokID      string    `json:"sessionId"`
	GrokTool    string    `json:"toolName"`
	GrokInput   fileInput `json:"toolInput"`
	Workspace   string    `json:"workspaceRoot"`
	Resolved    string    `json:"resolvedPath"`
	Truncated   bool      `json:"toolInputTruncated"`
}

func (e agentEvent) fileTool(harness string) (string, error) {
	name, input := e.ClaudeTool, e.ClaudeInput
	if harness == "grok" {
		name, input = e.GrokTool, e.GrokInput
	}
	var op string
	switch harness + "/" + name {
	case "claude/Read", "grok/ReadFile", "grok/Read", "grok/read_file":
		op = "read:"
	case "claude/Write", "claude/Edit", "claude/MultiEdit", "grok/Write", "grok/StrReplace", "grok/write", "grok/search_replace":
		op = "write:"
	default:
		return "", fmt.Errorf("unsupported tool %q; use individual file tools, not code mode or shell", name)
	}
	path := input.FilePath
	if harness == "grok" {
		path = input.Path
	}
	if e.Truncated || path == "" || filepath.Clean(path) != path ||
		input.FilePath != "" && input.Path != "" && input.FilePath != input.Path {
		return "", errors.New("missing, noncanonical or ambiguous file target")
	}
	if !filepath.IsAbs(path) {
		if !filepath.IsLocal(path) {
			return "", errors.New("file target outside checkout")
		}
		path = filepath.Join(e.Cwd, path)
	}
	rel, err := filepath.Rel(e.Cwd, path)
	if err != nil || !filepath.IsLocal(rel) || rel == "." || strings.ContainsAny(filepath.ToSlash(rel), ":\\") ||
		filepath.Join(e.Cwd, rel) != path || e.Resolved != "" && path != e.Resolved {
		return "", errors.New("file target outside checkout or inconsistent with resolved path")
	}
	first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	switch strings.ToLower(first) {
	case ".git", ".satelle", ".grok", ".claude":
		return "", errors.New("agent and authority controls are host-only")
	}
	// Walk from the root outwards, never through a link. File permissions
	// are exact, not directory globs. Only writes can target new files.
	cur := e.Cwd
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) && op == "write:" {
			break
		}
		if err != nil || info.Mode()&os.ModeSymlink != 0 ||
			cur != path && !info.IsDir() ||
			cur == path && (!info.Mode().IsRegular() || !hostfs.SingleLink(cur, info)) {
			return "", errors.New("invalid, missing or linked file target")
		}
	}
	return op + filepath.ToSlash(rel), nil
}

func runAgentHook(dir string, args []string) error {
	if len(args) != 3 {
		return errors.New("expected harness, repository and hook event")
	}
	harness, repo, phase := args[0], args[1], args[2]
	var e agentEvent
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 2<<20))
	if err != nil || len(data) == 2<<20 || json.Unmarshal(data, &e) != nil || e.Phase != phase {
		return errors.New("invalid hook event")
	}
	id := e.ClaudeID
	switch harness {
	case "grok":
		id = e.GrokID
		if current := os.Getenv("GROK_SESSION_ID"); current != "" && id != current {
			return errors.New("native session mismatch")
		}
	case "claude":
	default:
		return errors.New("unsupported harness")
	}
	root, err := filepath.EvalSymlinks(e.Cwd)
	if err != nil || !filepath.IsAbs(root) || root != e.Cwd || root != os.Getenv("CLAUDE_PROJECT_DIR") ||
		e.Workspace != "" && root != e.Workspace || !label.MatchString(id) || !label.MatchString(repo) {
		return errors.New("use a native session at the exact project root")
	}
	b := binding{agentProject: agentProject{harness, repo, root}, Session: id}
	var saved binding
	if err := readJSON(b.path(dir), &saved); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	bound := b.agentProject == saved.agentProject && id == saved.Session
	switch phase {
	case "SessionStart", "UserPromptSubmit":
		msg := fmt.Sprintf("Satelle 2 session %s (%s): unassigned. Stop and send this ID to the host by reply text.", id, repo)
		if bound && saved.check(dir, "session") == nil {
			msg = fmt.Sprintf("Satelle 2 session %s: %s at %s/%s epoch %d. Use individual file tools only. Stop and report any refusal.", id, saved.ID, repo, saved.Station, saved.Epoch)
		}
		return printJSON(map[string]any{"hookSpecificOutput": map[string]string{
			"hookEventName": phase, "additionalContext": msg,
		}})
	case "Stop":
		if bound && saved.check(dir, "session") == nil {
			return errors.New("live assignment; hand off evidence to the host")
		}
		return nil
	case "PreToolUse":
		if !bound {
			return fmt.Errorf("session %s has no matching host binding; reply with this ID", id)
		}
		tool, err := e.fileTool(harness)
		if err != nil {
			return err
		}
		return saved.check(dir, tool)
	default:
		return errors.New("unknown agent event")
	}
}
