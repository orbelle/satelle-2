package host

import (
	"cmp"
	"path/filepath"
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

const (
	grokLetters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	grokBegins  = grokLetters + "0123456789_. '"
	grokJoins   = ";&|<>$`\"={}!\n\t"
)

func grokOthers(reads, notes []string) (globs []string) {
	follow := map[string]string{}
	var begins []string
	for i, text := range slices.Concat(reads, notes) {
		for at := range len(text) + 1 {
			if _, known := follow[text[:at]]; !known {
				begins = append(begins, text[:at])
			}
			switch {
			case at < len(text):
				follow[text[:at]] += text[at : at+1]
			case i < len(reads):
				follow[text] = grokLetters
			default:
				follow[text] = "'"
			}
		}
	}
	for _, begin := range begins {
		others := strings.Map(func(c rune) rune {
			if strings.ContainsRune(follow[begin], c) {
				return -1
			}
			return c
		}, grokBegins)
		globs = append(globs, begin+"["+others+"]*")
	}
	return globs
}

func grokLedger(reads, notes []string) (args []string) {
	if len(reads) == 0 {
		return nil
	}
	program, _, _ := strings.Cut(reads[0], " ")
	base := filepath.Base(program)
	var shortReads, shortNotes, second []string
	for _, begins := range reads {
		args = append(args, "--allow", "Bash("+begins+"["+grokLetters+"]*)")
		short := base + strings.TrimPrefix(begins, program)
		shortReads, second = append(shortReads, short), append(second, begins+"* *", short+"* *", begins+"*'*", short+"*'*")
	}
	for _, begins := range notes {
		args = append(args, "--allow", "Bash("+begins+"'*')")
		short := base + strings.TrimPrefix(begins, program)
		shortNotes, second = append(shortNotes, short), append(second, begins+"''", short+"''", begins+"'*'*'*", short+"'*'*'*")
	}
	for _, glob := range slices.Concat(grokOthers(shortReads, shortNotes), []string{"* -*", base + "-*", "*[" + grokJoins + "]*"}, second) {
		args = append(args, "--deny", "Bash("+glob+")")
	}
	return args
}

var grokVerbs = map[string]string{"read_file": reading, "search_replace": editing, "write": editing, "run_terminal_command": running, "run_terminal_cmd": running}

const grokRule = `# The brief of Satelle

This repository is a Satelle factory. In a session that a person opened, run ` + "`satelle brief`" + ` once, before your first answer, and read what it prints. Do not run it again for a later prompt or for a call of a tool. Run it again only when the context was compacted.

Do not run it as a subagent, or when the prompt has the heading ` + "`" + factsHeading + "`" + `: Satelle wrote that prompt, and it holds what is needed.

This is the end of what ` + "`satelle grok install brief`" + ` wrote.
`

var grok = adapter{
	inWords: true,
	markers: []string{"GROK_SESSION_ID"},
	sets:    []string{"GROK_RESPECT_GITIGNORE=0"},
	levels:  []string{"low", "medium", "high", "xhigh", "max"},
	install: "curl -fsSL https://x.ai/cli/install.sh | bash",
	signIn:  "grok login",
	records: grokTrusts,
	rule: &rule{
		file:  ".grok/rules/satelle.md",
		text:  grokRule,
		needs: "grok uses that file only once a person has trusted the folder: in the question that grok asks there, or with grok --trust",
		runs:  "claude",
	},
	args: func(s session) []string {
		tools := []string{"read_file", "grep", "list_dir"}
		if len(s.writes) != 0 {
			tools = append(tools, "search_replace", "write")
		}
		if len(s.commands)+len(s.reads) != 0 {
			tools = append(tools, "run_terminal_cmd")
		}
		args := slices.Concat([]string{"--cwd", s.dir, "--session-id", s.id}, s.option("--model", s.model), s.option("--reasoning-effort", s.effort), []string{
			"--output-format", "streaming-messages-json", "--permission-mode", s.mode("dontAsk", "dontAsk", "auto"),
			"--no-subagents", "--no-memory", "--no-plan", "--disable-web-search", "--verbatim",
			"--tools", strings.Join(tools, ","), "--deny", "MCPTool",
		})
		for _, rule := range s.rules([]string{"Edit", "Write"}, "./", "Bash") {
			args = append(args, "--allow", rule)
		}
		for _, folder := range []string{s.facts, s.attached} {
			if folder != "" {
				args = append(args, "--allow", "Read("+folder+"/**)")
			}
		}
		return append(append(args, grokLedger(s.reads, s.notes)...), "--prompt-file", s.file)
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
