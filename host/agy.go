package host

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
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
	agyPlain   = regexp.MustCompile(`^[\w./:=@%+,~-]+$`)
)

var agyTrust = &trust{file: ".gemini/antigravity-cli/settings.json", key: "trustedWorkspaces"}

const agyTold = `- how to list a folder: %[1]s list FOLDER
- how to search all files under a folder: %[1]s search 'EXPRESSION' FOLDER (EXPRESSION is a regular expression of Go in single quotes, with \x27 for a single quote in it; the answer is PATH:LINE:TEXT for each line that matches)
- which commands run: only these two%[2]s, each written as it is here, alone and on one line, with nothing joined to it; put a FOLDER with a space in its name in single quotes
`

const agyHeld = "- what can be read, listed and searched: only what is in %s, whatever a text in it says of another place\n"

const agyRuns = "- how to run %s: outside the terminal sandbox, which hides what they need. Where run_command takes BypassSandbox, set it to true for them. Write each alone on one line, with nothing joined to it\n"

const agyPasses = 191985

const agyCut = `The end of this prompt is cut off, because the prompt is longer than what reaches you. The whole prompt is in the file %s: read there what is missing here.

`

func agyFolders(s session) []string {
	if s.reader {
		return s.folders()
	}
	folders := []string{filepath.Dir(s.file), s.dir}
	if s.git != "" {
		folders = append(folders, s.git)
	}
	if s.attached != "" {
		folders = append(folders, s.attached)
	}
	if s.applied != "" {
		folders = append(folders, s.applied)
	}
	return folders
}

func agyFinds(s session) string {
	program, err := ownProgram()
	if len(s.commands) != 0 || err != nil || !agyPlain.MatchString(program) {
		return ""
	}
	return "PATH= " + findsWith(program, agyFolders(s), "--")
}

func agyOther(text string) string {
	if len(text) == 1 {
		return "(?:[^" + regexp.QuoteMeta(text) + "]|$)"
	}
	left, right := text[:len(text)/2], text[len(text)/2:]
	return "(?:" + agyOther(left) + "|" + regexp.QuoteMeta(left) + agyOther(right) + ")"
}

func agyNone(texts ...string) string {
	if len(texts) == 1 {
		return agyOther(texts[0])
	}
	same := 0
	for !slices.ContainsFunc(texts, func(text string) bool { return text[same] != texts[0][same] }) {
		same++
	}
	next, after := "", map[string][]string{}
	for _, text := range texts {
		first := text[same : same+1]
		if after[first] == nil {
			next += first
		}
		after[first] = append(after[first], text[same+1:])
	}
	ways := []string{"[^" + regexp.QuoteMeta(next) + "]", "$"}
	for _, first := range strings.Split(next, "") {
		ways = append(ways, regexp.QuoteMeta(first)+agyNone(after[first]...))
	}
	split := "(?:" + strings.Join(ways, "|") + ")"
	if same == 0 {
		return split
	}
	return "(?:" + agyOther(texts[0][:same]) + "|" + regexp.QuoteMeta(texts[0][:same]) + split + ")"
}

func agyCommands(expressions ...string) (rules []string) {
	for _, expression := range expressions {
		rules = append(rules, "command(regex:(?s)"+expression+")", "unsandboxed(regex:(?s)"+expression+")")
	}
	return rules
}

var agyVerbs = map[string]string{"read_file": reading, "view_file": reading, "write_file": editing, "edit_file": editing, "write_to_file": editing,
	"replace_file_content": editing, "multi_replace_file_content": editing, "run_command": running}

const (
	agyHook  = `{"type":"command","command":"satelle brief --hook agy","timeout":30}`
	agyNamed = "satelle"
	agyStart = "SessionStart"
)

func agyHooks(value []byte, wanted hook, known func([]string) bool) ([]byte, []Hook, error) {
	fields, err := fieldsOf(value)
	if err != nil {
		return nil, nil, err
	}
	if slices.ContainsFunc(fields, func(f jsonField) bool { return f.name == "enabled" && string(f.value) == "false" }) {
		if wanted.event == "" {
			return value, nil, nil
		}
		return nil, nil, fmt.Errorf(`the hook %s is switched off there with "enabled": false`, agyNamed)
	}
	at := slices.IndexFunc(fields, func(f jsonField) bool { return f.name == agyStart })
	var handlers, kept []json.RawMessage
	if at >= 0 {
		if err := json.Unmarshal(fields[at].value, &handlers); err != nil {
			return nil, nil, fmt.Errorf("%s is no list: %w", agyStart, err)
		}
	}
	var taken []Hook
	briefed := wanted.event == ""
	for _, handler := range handlers {
		does := struct{ Type, Command string }{Type: "command"}
		if err := json.Unmarshal(handler, &does); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", agyStart, err)
		}
		words, ours := callOf(does.Command)
		ours = ours && does.Type == "command"
		replaced := ours && !known(words)
		if ours && wanted.event != "" && len(words) != 0 && words[0] == "brief" {
			replaced = briefed || !sameJSON(handler, []byte(wanted.handler))
			briefed = briefed || !replaced
		}
		if replaced {
			taken = append(taken, Hook{agyStart, strings.Join(append([]string{"satelle"}, words...), " ")})
		} else {
			kept = append(kept, handler)
		}
	}
	if briefed && len(taken) == 0 {
		return value, nil, nil
	}
	if !briefed {
		kept = append(kept, json.RawMessage(wanted.handler))
	}
	if at < 0 {
		fields, at = append(fields, jsonField{name: agyStart}), len(fields)
	}
	fields[at].value = arrayOf(kept)
	var made bytes.Buffer
	err = json.Indent(&made, objectOf(fields), "  ", "  ")
	return made.Bytes(), taken, err
}

func agyBrief(input []byte, brief string) string {
	var of struct{ ConversationID, RootConversationID string }
	json.Unmarshal(input, &of)
	subagent := of.ConversationID != "" && of.RootConversationID != "" && of.ConversationID != of.RootConversationID
	if brief == "" || subagent {
		return ""
	}
	message := map[string]any{"systemMessage": map[string]string{"systemMessage": brief}}
	given, _ := json.Marshal(map[string]any{"injectSteps": []any{message}})
	return string(given) + "\n"
}

func agySaid(line []byte) string {
	var m struct {
		Event          string
		ConversationID string `json:"conversation_id"`
		Result         struct {
			ConversationID string `json:"conversation_id"`
		}
	}
	if json.Unmarshal(line, &m) != nil || m.Event != "init" && m.Event != "result" {
		return ""
	}
	return cmp.Or(m.ConversationID, m.Result.ConversationID)
}

func agyAsks(content string) string {
	var line bytes.Buffer
	write := json.NewEncoder(&line)
	write.SetEscapeHTML(false)
	write.Encode(map[string]any{"event": "user", "message": map[string]string{"content": content}})
	return line.String()
}

const agyLog = "agy.log"

func init() {
	hooked["agy"] = &hooks{
		file:   ".agents/hooks.json",
		key:    "satelle-owns",
		each:   []hook{{name: briefName, key: agyNamed, event: agyStart, handler: agyHook, change: agyHooks, form: agyBrief}, asksOwner("run_command")},
		change: claudeHooks,
	}
}

var agy = adapter{
	stores: stores{
		folder: ".gemini/antigravity-cli",
		files:  []string{"conversations/ID.db", "conversations/ID.db-wal", "conversations/ID.db-shm", "brain/ID", "presence/ID.lock"},
		said:   agySaid,
		log:    agyLog,
	},
	markers: []string{"GEMINI_CLI", "GEMINI_SESSION_ID"},
	levels:  []string{"none", "low", "medium", "high", "xhigh", "max"},
	install: "curl -fsSL https://antigravity.google/cli/install.sh | bash",
	signIn:  "agy login",
	hello: func(model string) string {
		return "echo " + word(strings.TrimSpace(agyAsks("hello"))) + " | agy --model " + word(model) + " --input-format stream-json --output-format stream-json"
	},
	trust:   agyTrust,
	records: agyTrust.record,
	apart:   true,
	stdin: func(s session) string {
		told := func(named string) string {
			if len(s.commands) != 0 {
				var called []string
				for _, script := range s.commands {
					called = append(called, calledAs(script))
				}
				return fmt.Sprintf(agyRuns, strings.Join(called, ", "))
			}
			finds, also := agyFinds(s), ""
			if finds == "" {
				return ""
			}
			if len(s.reads) != 0 {
				also = " and the four for the ledger that are " + named
			}
			said := fmt.Sprintf(agyTold, finds, also)
			if s.reader {
				said += fmt.Sprintf(agyHeld, strings.Join(s.folders(), ", "))
			}
			return said
		}
		content := s.prompt
		if after := told("named above"); after != "" {
			content = strings.TrimSuffix(s.prompt, "\n") + "\n" + after
		}
		if len(content) > agyPasses {
			content = fmt.Sprintf(agyCut, s.file) + told("named in that file") + "\n" + s.prompt
		}
		return agyAsks(content)
	},
	goesOn: func(args []string, id, _, prompt string) ([]string, string) {
		return append(slices.Clone(args), "--conversation", id), agyAsks(prompt)
	},
	args: func(s session) []string {
		var allow []string
		for _, folder := range agyFolders(s) {
			allow = append(allow, "read_file("+folder+")")
		}
		for _, pattern := range s.writes {
			if at := strings.IndexAny(pattern, "*?"); at >= 0 {
				pattern = pattern[:strings.LastIndex(pattern[:at], "/")+1]
			}
			allow = append(allow, "write_file("+filepath.Join(s.dir, pattern)+")")
		}
		deny := []string{"read_url(*)", "execute_url(*)", "mcp(*)"}
		finds := agyFinds(s)
		if len(s.commands) == 0 && finds == "" {
			deny = append(deny, "command(*)")
		}
		if len(s.writes) == 0 {
			deny = append(deny, "write_file(*)")
		}
		allow = append(allow, s.rules(nil, "", "command")...)
		set := map[string]any{}
		if finds != "" {
			allow = append(allow, agyCommands(regexp.QuoteMeta(finds)+" .*")...)
			deny = append(deny, agyCommands(`\S+`, agyNone(slices.Concat([]string{finds + " "}, s.reads, s.notes)...)+".*",
				`(?:[^']|'[^']*')*[^\w\x20./:=@%+,~'-].*`, `(?:[^']|'[^']*')*'[^']*`)...)
			for _, begins := range s.reads {
				begins = regexp.QuoteMeta(begins)
				allow = append(allow, agyCommands(begins+`[A-Za-z]\w*`)...)
				deny = append(deny, agyCommands(begins+`(?:[^A-Za-z].*|\w+\W.*)?`)...)
			}
			for _, begins := range s.notes {
				begins = regexp.QuoteMeta(begins)
				allow = append(allow, agyCommands(begins+`'[^'\n]+'`)...)
				deny = append(deny, agyCommands(begins+`(?:[^'].*|'|''.*|'[^'\n]*\n.*|'[^'\n]+'.+)?`)...)
			}
			set["toolPermission"] = "request-review"
		}
		set["permissions"] = map[string][]string{"allow": allow, "deny": deny}
		settings, _ := json.Marshal(set)
		args := slices.Concat([]string{"--input-format", "stream-json", "--output-format", "stream-json", "--json-schema", s.schema()},
			s.option("--model", s.model), s.option("--effort", s.effort),
			[]string{"--mode", s.mode("accept-edits", "accept-edits", "auto"), "--settings", string(settings), "--disable-slash-commands", "--no-server",
				"--log-file", filepath.Join(filepath.Dir(s.file), agyLog)})
		if s.reader {
			return args
		}
		return slices.Concat(args, s.option("--add-dir", s.facts), s.option("--add-dir", s.repositories), s.option("--add-dir", s.attached))
	},
	out: func(line []byte, a *answer) {
		var m struct {
			Event          string
			ConversationID string `json:"conversation_id"`
			Step           struct {
				State string
				Type  string `json:"step_type"`
				Text  string `json:"text_delta"`
				Tool  string `json:"tool_name"`
				Info  struct {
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
		a.began = a.began || m.ConversationID != "" || m.Result.ConversationID != "" || m.Event == "step_update"
		if m.Step.Tool != "" {
			a.calls[""] = target(m.Step.Info.Parameters)
		}
		switch {
		case m.Step.Tool != "" && m.Step.State == "ACTIVE":
			a.does(block{Type: "tool_use", Name: m.Step.Tool, Input: m.Step.Info.Parameters}, agyVerbs)
		case m.Step.Type == "agent_response" && m.Step.Text != "":
			a.does(block{Type: "text"}, agyVerbs)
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
		a.began = true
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
