package host

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

func claudeAllows(data []byte) ([]string, error) {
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

var claudeVerbs = map[string]string{"Read": reading, "Edit": editing, "Write": editing, "Bash": running}

var claude = adapter{
	stdin:    func(s session) string { return s.prompt },
	markers:  []string{"CLAUDECODE", "CLAUDE_CODE_SESSION_ID", "CLAUDE_PROJECT_DIR"},
	levels:   []string{"low", "medium", "high", "xhigh", "max"},
	outranks: []string{"CLAUDE_CODE_EFFORT_LEVEL"},
	install:  "curl -fsSL https://claude.ai/install.sh | bash",
	signIn:   "claude auth login",
	records:  claudeTrusts,
	automode: &automode{
		file:    ".claude/settings.json",
		builtIn: "$defaults",
		read:    claudeAllows,
		write:   claudeAllow,
	},
	args: func(s session) []string {
		tools := []string{"Read", "Glob", "Grep"}
		if len(s.writes) != 0 {
			tools = append(tools, "Edit", "Write")
		}
		if len(s.commands) != 0 {
			tools = append(tools, "Bash")
		}
		args := slices.Concat([]string{"--print", "--session-id", s.id}, s.option("--model", s.model), s.option("--effort", s.effort), []string{
			"--output-format", "stream-json", "--verbose",
			"--permission-mode", s.mode("dontAsk", "dontAsk", "auto"), "--permission-prompts", "none",
			"--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands",
			"--json-schema", s.schema(), "--tools", strings.Join(tools, ","),
		}, s.option("--add-dir", s.facts))
		if rules := s.rules([]string{"Edit"}, "/", "Bash"); len(rules) != 0 {
			args = append(append(args, "--allowedTools"), rules...)
		}
		return args
	},
	out: func(line []byte, a *answer) {
		m, _ := readMessages(line, a, claudeVerbs)
		if m.Type == "system" && m.Subtype == "permission_denied" {
			a.refuse(cmp.Or(a.calls[m.ToolUseID], m.ToolName))
		}
		var event struct {
			Info struct {
				Status   string
				ResetsAt int64
			} `json:"rate_limit_info"`
		}
		if m.Type == "rate_limit_event" && json.Unmarshal(line, &event) == nil && event.Info.Status == "rejected" && event.Info.ResetsAt != 0 {
			a.until = time.Unix(event.Info.ResetsAt, 0)
		}
	},
	limit: func(said string, now time.Time) (time.Time, bool) {
		return claudeUntil(said, now), claudeLimit.MatchString(said)
	},
}
