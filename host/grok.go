package host

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

var (
	grokRefusal = regexp.MustCompile(`(?i)denied by permission policy|so it was not run|permission (prompt )?was (denied|dismissed)|user rejected|is ignored by \.gitignore and cannot be read`)
	grokLimit   = regexp.MustCompile(`(?i)\byou(['’]ve)? (hit|reached) your [^.]*\b(limit|cap)\b|\b(hit|reached) the (rate|credit) limit for your\b|\brun out of credits\b|\bfree-usage-exhausted\b`)
)

func grokTrusts(dir string) error {
	return inHome(".grok/trusted_folders.toml", func(data []byte) ([]byte, error) {
		kept := map[string]any{}
		if err := toml.Unmarshal(data, &kept); err != nil {
			return nil, err
		}
		folders, err := table(kept, "folders")
		if err != nil {
			return nil, err
		}
		known, err := table(folders, dir)
		if err != nil || known["trusted"] == true {
			return data, err
		}
		known["trusted"], known["decided_at"] = true, time.Now().Unix()
		return toml.Marshal(kept)
	})
}

var grokVerbs = map[string]string{"read_file": reading, "search_replace": editing, "write": editing, "run_terminal_command": running, "run_terminal_cmd": running}

var grok = adapter{
	inWords: true,
	markers: []string{"GROK_SESSION_ID"},
	sets:    []string{"GROK_RESPECT_GITIGNORE=0"},
	levels:  []string{"low", "medium", "high", "xhigh", "max"},
	install: "curl -fsSL https://x.ai/cli/install.sh | bash",
	signIn:  "grok login",
	records: grokTrusts,
	args: func(s session) []string {
		tools := []string{"read_file", "grep", "list_dir"}
		if len(s.writes) != 0 {
			tools = append(tools, "search_replace", "write")
		}
		if len(s.commands) != 0 {
			tools = append(tools, "run_terminal_cmd")
		}
		args := slices.Concat([]string{"--cwd", s.dir, "--session-id", s.id}, s.option("--model", s.model), s.option("--reasoning-effort", s.effort), []string{
			"--output-format", "streaming-messages-json", "--permission-mode", s.mode("dontAsk", "dontAsk", "auto"),
			"--no-subagents", "--no-memory", "--no-plan", "--disable-web-search", "--verbatim",
			"--tools", strings.Join(tools, ","),
		})
		for _, rule := range s.rules([]string{"Edit", "Write"}, "./", "Bash") {
			args = append(args, "--allow", rule)
		}
		for _, folder := range []string{s.facts, s.attached} {
			if folder != "" {
				args = append(args, "--allow", "Read("+folder+"/**)")
			}
		}
		return append(args, "--prompt-file", s.file)
	},
	out: func(line []byte, a *answer) {
		m, blocks := readMessages(line, a, grokVerbs)
		for _, b := range blocks {
			if b.Type == "tool_result" && b.IsError && grokRefusal.Match(b.Content) {
				a.refuse(cmp.Or(a.calls[b.ToolUseID], string(b.Content)))
			}
		}
		if m.Type != "result" {
			return
		}
		if m.IsError && len(a.refused) == 0 && grokRefusal.MatchString(a.fault) {
			a.refuse(a.fault)
		}
		if !m.IsError {
			a.judgedInWords(m.Result)
		}
	},
	limit: func(said string, _ time.Time) (time.Time, bool) { return time.Time{}, grokLimit.MatchString(said) },
}
