package host

import (
	"cmp"
	"slices"
	"strings"
)

var claude = adapter{
	stdin:   func(s session) string { return s.prompt },
	markers: []string{"CLAUDECODE", "CLAUDE_CODE_SESSION_ID", "CLAUDE_PROJECT_DIR"},
	install: "curl -fsSL https://claude.ai/install.sh | bash",
	signIn:  "claude auth login",
	args: func(s session) []string {
		tools := []string{"Read", "Glob", "Grep"}
		if len(s.writes) != 0 {
			tools = append(tools, "Edit", "Write")
		}
		if len(s.commands) != 0 {
			tools = append(tools, "Bash")
		}
		args := slices.Concat([]string{"--print", "--session-id", s.id}, s.option("--model", s.model), []string{
			"--output-format", "stream-json", "--verbose",
			"--permission-mode", s.mode("dontAsk", "dontAsk", "auto"), "--permission-prompts", "none",
			"--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands",
			"--json-schema", verdictSchema, "--tools", strings.Join(tools, ","),
		}, s.option("--add-dir", s.facts))
		if rules := s.rules([]string{"Edit"}, "/", "Bash"); len(rules) != 0 {
			args = append(append(args, "--allowedTools"), rules...)
		}
		return args
	},
	out: func(line []byte, a *answer) {
		m, _ := readMessages(line, a)
		if m.Type == "system" && m.Subtype == "permission_denied" {
			a.refuse(cmp.Or(a.calls[m.ToolUseID], m.ToolName))
		}
	},
}
