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
	agyRefusal = regexp.MustCompile(`(?s)\bPermission denied for (\w+)\((.*)\)`)
	agyLimit   = regexp.MustCompile(`(?i)\bquota (reached|exhausted)\b`)
	agyResets  = regexp.MustCompile(`(?i)\bresets in ((?:\d+[dhms] ?)+)`)
)

var agyTrust = &trust{file: ".gemini/antigravity-cli/settings.json", key: "trustedWorkspaces"}

var agy = adapter{
	markers: []string{"GEMINI_CLI", "GEMINI_SESSION_ID"},
	levels:  []string{"none", "low", "medium", "high", "xhigh", "max"},
	install: "curl -fsSL https://antigravity.google/cli/install.sh | bash",
	signIn:  "agy login",
	trust:   agyTrust,
	records: agyTrust.record,
	stdin: func(s session) string {
		var line bytes.Buffer
		write := json.NewEncoder(&line)
		write.SetEscapeHTML(false)
		write.Encode(map[string]any{"event": "user", "message": map[string]string{"content": s.prompt}})
		return line.String()
	},
	args: func(s session) []string {
		allow := []string{"read_file(" + filepath.Dir(s.file) + ")", "read_file(" + s.dir + ")"}
		if s.git != "" {
			allow = append(allow, "read_file("+s.git+")")
		}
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
			s.option("--model", s.model), s.option("--effort", s.effort),
			[]string{"--mode", s.mode("accept-edits", "accept-edits", "auto"), "--settings", string(settings), "--disable-slash-commands", "--no-server"},
			s.option("--add-dir", s.facts))
	},
	out: func(line []byte, a *answer) {
		var m struct {
			Event string
			Step  struct {
				Tool string `json:"tool_name"`
				Info struct {
					Parameters map[string]any
					Error      struct{ Message string }
				} `json:"tool_info"`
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
			a.calls[""] = target(m.Step.Info.Parameters)
		}
		if denied := agyRefusal.FindStringSubmatch(m.Step.Info.Error.Message); denied != nil {
			a.refuse(denied[1] + " " + denied[2])
		}
		if m.Event != "result" {
			return
		}
		a.session = m.Result.ConversationID
		for i, d := range m.Result.Denied {
			if i == len(m.Result.Denied)-1 {
				d.Action += " " + a.calls[""]
			}
			a.refuse(d.Action)
		}
		if fault := strings.Trim(string(m.Result.Error), `"`); fault != "" && fault != "null" {
			a.fault = fault
			return
		}
		a.judged(m.Result.Output)
	},
	limit: func(said string, now time.Time) (until time.Time, reached bool) {
		var wait engine.Duration
		if m := agyResets.FindStringSubmatch(said); m != nil && wait.UnmarshalText([]byte(strings.ReplaceAll(m[1], " ", ""))) == nil {
			until = now.Add(time.Duration(wait))
		}
		return until, agyLimit.MatchString(said)
	},
}
