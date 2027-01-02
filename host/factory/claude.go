package factory

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	claudeLimit  = regexp.MustCompile(`(?i)^you['’]ve hit your .*\blimit\b`)
	claudeResets = regexp.MustCompile(`\bresets (\d{1,2}(?::\d{2})?[ap]m) \(([^)]+)\)`)
)

func claudeUntil(said string, now time.Time) time.Time {
	m := claudeResets.FindStringSubmatch(said)
	if m == nil {
		return time.Time{}
	}
	layout := "3pm"
	if strings.Contains(m[1], ":") {
		layout = "3:04pm"
	}
	clock, err := time.Parse(layout, m[1])
	zone, unknown := time.LoadLocation(m[2])
	if err != nil || unknown != nil {
		return time.Time{}
	}
	day := now.In(zone)
	until := time.Date(day.Year(), day.Month(), day.Day(), clock.Hour(), clock.Minute(), 0, 0, zone)
	if !until.After(now) {
		until = until.AddDate(0, 0, 1)
	}
	return until
}

func claudeTrusts(dir string) error {
	return inHome(".claude.json", func(data []byte) ([]byte, error) {
		kept := map[string]any{}
		if len(data) != 0 {
			read := json.NewDecoder(bytes.NewReader(data))
			read.UseNumber()
			if err := read.Decode(&kept); err != nil {
				return nil, err
			}
		}
		projects, err := table(kept, "projects")
		if err != nil {
			return nil, err
		}
		project, err := table(projects, dir)
		if err != nil || project["hasTrustDialogAccepted"] == true {
			return data, err
		}
		project["hasTrustDialogAccepted"] = true
		return json.MarshalIndent(kept, "", "  ")
	})
}

func claudeSettings(data []byte) (settings, mode map[string]any, err error) {
	settings = map[string]any{}
	if len(bytes.TrimSpace(data)) != 0 {
		read := json.NewDecoder(bytes.NewReader(data))
		read.UseNumber()
		if err := read.Decode(&settings); err != nil {
			return nil, nil, fmt.Errorf("it is no JSON object: %w", err)
		}
		if settings == nil {
			return nil, nil, errors.New("it is no JSON object")
		}
		if _, err := read.Token(); err != io.EOF {
			return nil, nil, errors.New("more text follows the JSON object")
		}
	}
	mode, err = table(settings, "autoMode")
	return settings, mode, err
}

func ClaudeAllows(data []byte) ([]string, error) {
	_, mode, err := claudeSettings(data)
	if err != nil || mode["allow"] == nil {
		return nil, err
	}
	all, ok := mode["allow"].([]any)
	list := make([]string, len(all))
	for i := range all {
		if list[i], ok = all[i].(string); !ok {
			break
		}
	}
	if !ok {
		return nil, errors.New("autoMode.allow is no list of sentences")
	}
	return list, nil
}

func claudeAllow(data []byte, list []string) ([]byte, error) {
	settings, mode, err := claudeSettings(data)
	if err != nil {
		return nil, err
	}
	mode["allow"] = list
	var made bytes.Buffer
	write := json.NewEncoder(&made)
	write.SetEscapeHTML(false)
	write.SetIndent("", "  ")
	err = write.Encode(settings)
	return made.Bytes(), err
}

const (
	BriefHook     = `{"type":"command","command":"satelle brief","timeout":30}`
	beforeCommand = "PreToolUse"
	afterActs     = "PostToolBatch"
	runsCommands  = "Bash|Monitor"
	orGoesOn      = " || exit 1"
)

func claudeCalls(line string) string {
	command, _ := json.Marshal(line + orGoesOn)
	return `{"type":"command","command":` + string(command) + `,"timeout":30}`
}

func asksOwner(matcher string) HookLine {
	return HookLine{Name: ownsName, Event: beforeCommand, matcher: matcher, Handler: claudeCalls("satelle " + ChangesCommand), Calls: []string{ChangesCommand}}
}

func (h HookLine) group() json.RawMessage {
	if h.matcher == "" {
		return json.RawMessage(`{"hooks":[` + h.Handler + `]}`)
	}
	matcher, _ := json.Marshal(h.matcher)
	return json.RawMessage(`{"matcher":` + string(matcher) + `,"hooks":[` + h.Handler + `]}`)
}

func (h HookLine) matches(group []jsonField) bool {
	at := slices.IndexFunc(group, func(f jsonField) bool { return f.name == "matcher" })
	if at < 0 || h.matcher == "" {
		return at < 0 && h.matcher == ""
	}
	matcher, _ := json.Marshal(h.matcher)
	return SameJSON(group[at].value, matcher)
}

var claudeOldCall = regexp.MustCompile(`"\$p" (hook(?:-v2)?) (claude) (\w+)`)

func claudeCall(command string) (words []string, ours bool) {
	if strings.Contains(command, ".satelle/runtime") && strings.Contains(command, "hook-binary") {
		if m := claudeOldCall.FindStringSubmatch(command); m != nil {
			return m[1:], true
		}
	}
	return callOf(command)
}

func (h HookLine) isCalledBy(command string) bool {
	if strings.Contains(h.Handler, orGoesOn) {
		command = strings.TrimSuffix(command, orGoesOn)
	}
	words, ours := callOf(command)
	return ours && len(h.Calls) != 0 && slices.Equal(words, h.Calls)
}

func ClaudeHooks(value []byte, wanted HookLine, known func([]string) bool) ([]byte, []Hook, error) {
	events, err := fieldsOf(value)
	if err != nil {
		return nil, nil, err
	}
	var now []jsonField
	var taken []Hook
	there, added := wanted.Event == "", false
	for _, event := range events {
		var groups, kept []json.RawMessage
		if err := json.Unmarshal(event.value, &groups); err != nil {
			return nil, nil, fmt.Errorf("%s is no list: %w", event.name, err)
		}
		for _, group := range groups {
			parts, err := fieldsOf(group)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", event.name, err)
			}
			fits := event.name == wanted.Event && wanted.matches(parts)
			at := slices.IndexFunc(parts, func(f jsonField) bool { return f.name == "hooks" })
			var handlers, stay []json.RawMessage
			if at < 0 || json.Unmarshal(parts[at].value, &handlers) != nil {
				return nil, nil, fmt.Errorf("%s has a group without a list of hooks", event.name)
			}
			for _, handler := range handlers {
				var does struct{ Type, Command string }
				if err := json.Unmarshal(handler, &does); err != nil {
					return nil, nil, fmt.Errorf("%s: %w", event.name, err)
				}
				words, ours := claudeCall(does.Command)
				ours = ours && does.Type == "command"
				replaced := ours && !known(words)
				is := fits && SameJSON(handler, []byte(wanted.Handler))
				if does.Type == "command" && event.name == wanted.Event && wanted.isCalledBy(does.Command) {
					words, replaced = wanted.Calls, there || !is
				}
				there = there || is && !replaced
				if replaced {
					taken = append(taken, Hook{event.name, strings.Join(append([]string{"satelle"}, words...), " ")})
				} else {
					stay = append(stay, handler)
				}
			}
			if len(stay) != len(handlers) {
				parts[at].value = arrayOf(stay)
				group = objectOf(parts)
			}
			if len(stay) != 0 || len(handlers) == 0 {
				kept = append(kept, group)
			}
		}
		if event.name == wanted.Event && !there {
			kept = append(kept, wanted.group())
			there, added = true, true
		}
		if len(kept) != 0 || len(groups) == 0 {
			now = append(now, jsonField{event.name, arrayOf(kept)})
		}
	}
	if !there {
		now = append(now, jsonField{wanted.Event, arrayOf([]json.RawMessage{wanted.group()})})
		added = true
	}
	if !added && len(taken) == 0 {
		return value, nil, nil
	}
	var made bytes.Buffer
	err = json.Indent(&made, objectOf(now), "  ", "  ")
	return made.Bytes(), taken, err
}

var claudeVerbs = map[string]string{"Read": reading, "Edit": editing, "Write": editing, "Bash": running}

func claudeJudges(reads []string) string {
	program, _, _ := strings.Cut(reads[0], " ")
	hook := map[string]any{"type": "command", "command": program + " " + JudgesCommand + " " + program + " || exit 2", "onFailure": "block"}
	settings, _ := json.Marshal(map[string]any{"hooks": map[string]any{"PreToolUse": []any{map[string]any{"matcher": "Bash", "hooks": []any{hook}}}}})
	return string(settings)
}

func claudeAtWork(s AgentSession) string {
	var events []jsonField
	add := func(h HookLine) { events = append(events, jsonField{h.Event, arrayOf([]json.RawMessage{h.group()})}) }
	if s.Asks != "" {
		add(HookLine{Event: beforeCommand, matcher: runsCommands, Handler: claudeCalls(s.Asks)})
	}
	if s.Gives != "" {
		add(HookLine{Event: afterActs, Handler: claudeCalls(s.Gives)})
	}
	if len(events) == 0 {
		return ""
	}
	return `{"hooks":` + string(objectOf(events)) + `}`
}

func claudeEnds(in io.Reader) (bool, error) {
	var batch struct {
		Calls []struct {
			Tool string `json:"tool_name"`
		} `json:"tool_calls"`
	}
	if err := json.NewDecoder(in).Decode(&batch); err != nil {
		return false, fmt.Errorf("what the agent did cannot be read: %w", err)
	}
	for _, call := range batch.Calls {
		if call.Tool == "StructuredOutput" {
			return true, nil
		}
	}
	return false, nil
}

func claudeGives(words string) any {
	return map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": afterActs, "additionalContext": words}}
}

func claudeRunning(home string, due map[string]*Left) (map[string][]string, error) {
	dir := filepath.Join(home, "sessions")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	naming := map[string][]string{}
	for _, e := range entries {
		pid, is := strings.CutSuffix(e.Name(), ".json")
		if !is {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		var said struct{ SessionID string }
		if json.Unmarshal(data, &said) != nil || due[said.SessionID] == nil {
			continue
		}
		for _, o := range entries {
			if o == e || strings.HasPrefix(o.Name(), pid+".") && strings.HasSuffix(o.Name(), ".key") {
				naming[said.SessionID] = append(naming[said.SessionID], filepath.Join(dir, o.Name()))
			}
		}
	}
	return naming, nil
}

var ClaudeNames = regexp.MustCompile(`[^A-Za-z0-9]`)

func claudeEmpties(home, dir string) error {
	project := filepath.Join(home, "projects", ClaudeNames.ReplaceAllString(dir, "-"))
	return removeEmpty(filepath.Join(project, "memory"), project)
}

func init() {
	Hooked["claude"] = &Hooks{
		File: ".claude/settings.json",
		dir:  "CLAUDE_PROJECT_DIR",
		Key:  "hooks",
		Each: []HookLine{{Name: briefName, Event: "SessionStart", Handler: BriefHook, Calls: []string{"brief"}, again: true}, asksOwner(runsCommands),
			{Name: stopName, Event: "Stop", Handler: claudeCalls("satelle " + StopCommand), Calls: []string{StopCommand}}},
		Change: ClaudeHooks,
	}
}

var Claude = adapter{
	Stores: stores{
		Variable: "CLAUDE_CONFIG_DIR",
		folder:   ".claude",
		files:    []string{"projects/*/ID.jsonl", "projects/*/ID", "file-history/ID", "session-env/ID"},
		naming:   claudeRunning,
		empties:  claudeEmpties,
	},
	Stdin:    func(s AgentSession) string { return s.Prompt },
	GoesOn:   func(args []string, _, _, prompt string) ([]string, string) { return resuming(args), prompt },
	session:  "CLAUDE_CODE_SESSION_ID",
	Markers:  []string{"CLAUDECODE", "CLAUDE_CODE_SESSION_ID", "CLAUDE_PROJECT_DIR"},
	levels:   []string{"low", "medium", "high", "xhigh", "max"},
	outranks: []string{"CLAUDE_CODE_EFFORT_LEVEL"},
	Install:  "curl -fsSL https://claude.ai/install.sh | bash",
	SignIn:   "claude auth login",
	Records:  claudeTrusts,
	automode: &automode{
		file:    ".claude/settings.json",
		builtIn: "$defaults",
		read:    ClaudeAllows,
		write:   claudeAllow,
	},
	toolless: &toolless{sets: []string{"CLAUDE_CODE_DISABLE_ATTACHMENTS=1", "DISABLE_COMPACT=1"}, most: 400000},
	AtWork:   &atWork{Most: 10000, Ends: claudeEnds, Gives: claudeGives},
	Args: func(s AgentSession) []string {
		tools := []string{"Read", "Glob", "Grep"}
		if len(s.Writes) != 0 {
			tools = append(tools, "Edit", "Write")
		}
		if len(s.Commands)+len(s.Reads) != 0 {
			tools = append(tools, "Bash")
		}
		if s.NoTools {
			tools = nil
		}
		args := slices.Concat([]string{"--print", "--session-id", s.ID}, s.option("--model", s.Model), s.option("--effort", s.Effort), []string{
			"--output-format", "stream-json", "--verbose",
			"--permission-mode", s.mode("dontAsk", "dontAsk", "auto"), "--permission-prompts", "none",
			"--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands",
			"--json-schema", s.Schema(), "--tools", strings.Join(tools, ","),
		}, s.option("--add-dir", s.Facts), s.option("--add-dir", s.Repositories), s.option("--add-dir", s.Attached))
		if s.Reader {
			args = append(args, "--add-dir", filepath.Dir(s.File))
		}
		rules := s.rules([]string{"Edit"}, "/", "Bash")
		if len(s.Reads) != 0 {
			args = append(args, "--settings", claudeJudges(s.Reads))
			for _, begins := range slices.Concat(s.Reads, s.Notes) {
				rules = append(rules, "Bash("+begins+"*)")
			}
		} else if hooks := claudeAtWork(s); hooks != "" {
			args = append(args, "--settings", hooks)
		}
		if len(rules) != 0 {
			args = append(append(args, "--allowedTools"), rules...)
		}
		if s.NoTools {
			args = append(args, "--disallowedTools", "mcp__*")
		}
		return args
	},
	Out: func(line []byte, a *Answer) {
		m, _ := readMessages(line, a, claudeVerbs)
		if m.Type == "system" && m.Subtype == "permission_denied" {
			a.refuse(cmp.Or(a.Calls[m.ToolUseID], m.ToolName))
		}
		var event struct {
			Info struct {
				Status   string
				ResetsAt int64
			} `json:"rate_limit_info"`
		}
		if m.Type == "rate_limit_event" && json.Unmarshal(line, &event) == nil && event.Info.Status == "rejected" && event.Info.ResetsAt != 0 {
			a.Until = time.Unix(event.Info.ResetsAt, 0)
		}
	},
	Limit: func(said string, now time.Time) (time.Time, bool) {
		return claudeUntil(said, now), claudeLimit.MatchString(said)
	},
}
