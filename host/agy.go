package host

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

var (
	agyRefusal = regexp.MustCompile(`(?i)\bdenied\b`)
	agyLimit   = regexp.MustCompile(`(?i)\bquota (reached|exhausted)\b`)
	agyResets  = regexp.MustCompile(`(?i)\bresets in ((?:\d+[dhms] ?)+)`)
)

var agy = adapter{
	markers: []string{"GEMINI_CLI", "GEMINI_SESSION_ID"},
	install: "curl -fsSL https://antigravity.google/cli/install.sh | bash",
	signIn:  "agy login",
	stdin: func(s session) string {
		var line bytes.Buffer
		write := json.NewEncoder(&line)
		write.SetEscapeHTML(false)
		write.Encode(map[string]any{"event": "user", "message": map[string]string{"content": s.prompt}})
		return line.String()
	},
	args: func(s session) []string {
		allow := []string{"read_file(" + filepath.Dir(s.file) + ")", "read_file(" + s.dir + ")"}
		for _, pattern := range s.writes {
			if at := strings.IndexAny(pattern, "*?"); at >= 0 {
				pattern = pattern[:strings.LastIndex(pattern[:at], "/")+1]
			}
			allow = append(allow, "write_file("+filepath.Join(s.dir, pattern)+")")
		}
		deny := []string{"read_url(*)", "execute_url(*)", "mcp(*)"}
		if len(s.commands) == 0 {
			deny = append(deny, "command(*)")
		}
		if len(s.writes) == 0 {
			deny = append(deny, "write_file(*)")
		}
		settings, _ := json.Marshal(map[string]any{"permissions": map[string][]string{
			"allow": append(allow, s.rules(nil, "", "command")...), "deny": deny}})
		return slices.Concat([]string{"--input-format", "stream-json", "--output-format", "stream-json", "--json-schema", verdictSchema},
			s.option("--model", s.model),
			[]string{"--mode", s.mode("accept-edits", "accept-edits", "auto"), "--settings", string(settings), "--disable-slash-commands", "--no-server"},
			s.option("--add-dir", s.facts))
	},
	out: func(line []byte, a *answer) {
		var m struct {
			Event string
			Step  struct {
				Tool string                               `json:"tool_name"`
				Info struct{ Parameters json.RawMessage } `json:"tool_info"`
			} `json:"step_update"`
			Result struct {
				ConversationID string `json:"conversation_id"`
				Error          json.RawMessage
				Output         json.RawMessage           `json:"structured_output"`
				Denied         []struct{ Action string } `json:"denied_actions"`
			}
		}
		if json.Unmarshal(line, &m) != nil {
			return
		}
		if m.Step.Tool != "" {
			a.calls[""] = m.Step.Tool + " " + string(m.Step.Info.Parameters)
		}
		if m.Event != "result" {
			return
		}
		a.session = m.Result.ConversationID
		if fault := strings.Trim(string(m.Result.Error), `"`); fault != "" && fault != "null" {
			a.fault = fault
			return
		}
		a.judged(m.Result.Output)
		if len(m.Result.Denied) == 0 || a.verdict != "" {
			return
		}
		var kinds []string
		for _, d := range m.Result.Denied {
			kinds = append(kinds, d.Action)
		}
		a.refused = strings.Join(kinds, ", ")
		if last := []rune(veil(a.calls[""])); len(last) != 0 {
			a.refused += "; the last thing it asked for: " + string(last[:min(len(last), 300)])
		}
	},
	err: func(line string, a *answer) {
		if agyRefusal.MatchString(line) {
			a.refuse(strings.TrimSpace(line))
		}
	},
	limit: func(said string, now time.Time) (until time.Time, reached bool) {
		var wait engine.Duration
		if m := agyResets.FindStringSubmatch(said); m != nil && wait.UnmarshalText([]byte(strings.ReplaceAll(m[1], " ", ""))) == nil {
			until = now.Add(time.Duration(wait))
		}
		return until, agyLimit.MatchString(said)
	},
}
