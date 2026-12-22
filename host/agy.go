package host

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

var agyRefusal = regexp.MustCompile(`(?i)\bdenied\b`)

var agy = adapter{
	whole:   true,
	markers: []string{"GEMINI_CLI", "GEMINI_SESSION_ID"},
	install: "curl -fsSL https://antigravity.google/cli/install.sh | bash",
	signIn:  "agy login",
	args: func(s session) []string {
		mode := "accept-edits"
		if len(s.writes)+len(s.commands) == 0 {
			mode = "plan"
		}
		rules := s.rules([]string{"write_file"}, "", "command")
		settings, _ := json.Marshal(map[string]any{"permissions": map[string]any{"allow": append([]string{}, rules...)}})
		return slices.Concat([]string{"--output-format", "json", "--json-schema", verdictSchema}, s.option("--model", s.model),
			[]string{"--mode", mode, "--settings", string(settings), "--disable-slash-commands", "--no-server"},
			s.option("--add-dir", s.facts), []string{"--print", s.prompt})
	},
	out: func(envelope []byte, a *answer) {
		var m struct {
			ConversationID string `json:"conversation_id"`
			Error          json.RawMessage
			Output         json.RawMessage `json:"structured_output"`
		}
		if json.Unmarshal(envelope, &m) != nil {
			return
		}
		a.session = m.ConversationID
		if fault := strings.Trim(string(m.Error), `"`); fault != "" && fault != "null" {
			a.fault = fault
			return
		}
		a.judged(m.Output)
	},
	err: func(line string, a *answer) {
		if agyRefusal.MatchString(line) {
			a.refuse(strings.TrimSpace(line))
		}
	},
}
