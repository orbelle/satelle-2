package host

import (
	"bytes"
	"encoding/json"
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

var agyTrust = &trust{file: ".gemini/antigravity-cli/settings.json", key: "trustedWorkspaces"}

var agy = adapter{
	markers: []string{"GEMINI_CLI", "GEMINI_SESSION_ID"},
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
		permissions := map[string][]string{"allow": append([]string{}, s.rules([]string{"write_file"}, "", "command")...)}
		if len(s.commands) == 0 {
			permissions["deny"] = append(permissions["deny"], "command(*)")
		}
		if len(s.writes) == 0 {
			permissions["deny"] = append(permissions["deny"], "write_file(*)")
		}
		settings, _ := json.Marshal(map[string]any{"permissions": permissions})
		return slices.Concat([]string{"--input-format", "stream-json", "--output-format", "stream-json", "--json-schema", verdictSchema},
			s.option("--model", s.model),
			[]string{"--mode", s.mode("accept-edits", "accept-edits", "auto"), "--settings", string(settings), "--disable-slash-commands", "--no-server"},
			s.option("--add-dir", s.facts))
	},
	out: func(line []byte, a *answer) {
		var m struct {
			Event  string
			Result struct {
				ConversationID string `json:"conversation_id"`
				Error          json.RawMessage
				Output         json.RawMessage `json:"structured_output"`
			}
		}
		if json.Unmarshal(line, &m) != nil || m.Event != "result" {
			return
		}
		a.session = m.Result.ConversationID
		if fault := strings.Trim(string(m.Result.Error), `"`); fault != "" && fault != "null" {
			a.fault = fault
			return
		}
		a.judged(m.Result.Output)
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
