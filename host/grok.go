package host

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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
	grokJoins   = ";&|<>$`\"={}!\n\t"
)

const grokTold = `- which commands run: only these three, and those for the ledger where this prompt names them, each written as it is here, alone and on one line, with nothing joined to it
- how to list a folder: %[1]s list FOLDER
- how to search all files under a folder: %[1]s search 'EXPRESSION' FOLDER (EXPRESSION is a regular expression of Go; the answer is PATH:LINE:TEXT for each line that matches)
- how to read a file: %[1]s read FILE, or for a part of a long one: %[1]s read FILE FIRST LAST (the numbers of its lines; the answer is LINE:TEXT for each)
- how EXPRESSION, FOLDER and FILE are written: in single quotes, and without any of ' ; & | < > $ " = { } !, a backtick or a word that begins with -; in EXPRESSION a . takes the place of such a sign
- what can be read, listed and searched: only what is in %[2]s, whatever a text in it says of another place
`

func grokFinds(s session) string {
	program, _ := readerProgram()
	return findsWith(program, s.folders(), "do")
}

func grokOthers(reads, whole []string) (globs []string) {
	next := map[string]string{"": "/"}
	begins := []string{""}
	follows := func(begin, signs string) {
		if _, known := next[begin]; !known {
			begins = append(begins, begin)
		}
		if !strings.Contains(next[begin], signs) {
			next[begin] += signs
		}
	}
	for _, text := range slices.Concat(reads, whole) {
		for at := range len(text) {
			follows(text[:at], text[at:at+1])
		}
	}
	for _, text := range reads {
		follows(text, grokLetters)
	}
	for _, begin := range begins {
		globs = append(globs, begin+"[!"+next[begin]+"]*")
	}
	return globs
}

func grokRunning(finds string, reads, notes []string) (args []string) {
	program, _, _ := strings.Cut(finds, " ")
	base := filepath.Base(program)
	short := func(begins string) string { return base + strings.TrimPrefix(begins, program) }
	args = append(args, "--allow", "Bash("+finds+" *)")
	shortReads, shortWhole := []string{}, []string{short(finds) + " "}
	var more []string
	for _, begins := range reads {
		args = append(args, "--allow", "Bash("+begins+"["+grokLetters+"]*)")
		shortReads = append(shortReads, short(begins))
		for _, begins := range []string{begins, short(begins)} {
			more = append(more, begins+"* *", begins+"*'*")
		}
	}
	for _, begins := range notes {
		args = append(args, "--allow", "Bash("+begins+"[!' ]*)")
		shortWhole = append(shortWhole, short(begins))
		for _, begins := range []string{begins, short(begins)} {
			more = append(more, begins+" *", begins+"''", begins+"'*[!']", begins+"'*'*'*", begins+"*[*]*", begins+"*[?]*", begins+"*[~]*", begins+"*[[]*")
		}
	}
	for _, glob := range slices.Concat(grokOthers(shortReads, shortWhole), []string{"* -*", base + "-*", "*[" + grokJoins + "]*"}, more) {
		args = append(args, "--deny", "Bash("+glob+")")
	}
	return args
}

var grokVerbs = map[string]string{"read_file": reading, "search_replace": editing, "write": editing, "run_terminal_command": running, "run_terminal_cmd": running}

var grokSeeded = regexp.MustCompile(`(?m)^\[hostStorage\] seeded host-native storage for session (\S+)`)

func grokLogs(home string, due map[string]*left) (map[string][]string, error) {
	host := filepath.Join(home, "agent-host")
	logs, err := os.ReadDir(filepath.Join(host, "daemon-logs"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	beside, err := os.ReadDir(host)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	traces, err := os.ReadDir(filepath.Join(home, "memtrace"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	first := time.Now()
	for _, l := range due {
		if l.Began.Before(first) {
			first = l.Began
		}
	}
	naming := map[string][]string{}
	for _, e := range logs {
		daemon, is := strings.CutSuffix(e.Name(), ".log")
		info, err := e.Info()
		if !is || errors.Is(err, fs.ErrNotExist) || err == nil && info.ModTime().Before(first) {
			continue
		}
		path := filepath.Join(host, "daemon-logs", e.Name())
		data, fault := os.ReadFile(path)
		if err := errors.Join(err, fault); err != nil {
			return nil, err
		}
		seeded := grokSeeded.FindAllSubmatch(data, -1)
		if len(seeded) == 0 {
			continue
		}
		id := string(seeded[0][1])
		if due[id] == nil || slices.ContainsFunc(seeded, func(m [][]byte) bool { return string(m[1]) != id }) {
			continue
		}
		paths := []string{path}
		for _, o := range beside {
			if strings.HasPrefix(o.Name(), daemon+"-") && strings.HasSuffix(o.Name(), ".remote-settings.json") {
				paths = append(paths, filepath.Join(host, o.Name()))
			}
		}
		pid, _, _ := strings.Cut(strings.TrimPrefix(daemon, "daemon-"), "-")
		for _, o := range traces {
			at, of, _ := strings.Cut(strings.TrimSuffix(o.Name(), ".jsonl"), "-")
			if seconds, err := strconv.ParseInt(at, 10, 64); err == nil && of == pid && seconds >= due[id].Began.Unix() && seconds <= info.ModTime().Unix() {
				paths = append(paths, filepath.Join(home, "memtrace", o.Name()))
			}
		}
		naming[id] = append(naming[id], paths...)
	}
	return naming, nil
}

func grokFolder(home, dir string) (string, error) {
	at := filepath.Join(home, "sessions")
	entries, err := os.ReadDir(at)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	for _, e := range entries {
		if of, err := url.PathUnescape(e.Name()); err == nil && of == dir {
			return filepath.Join(at, e.Name()), nil
		}
	}
	return "", err
}

func grokPrompts(home, dir string) (string, error) {
	at, err := grokFolder(home, dir)
	if at == "" {
		return "", err
	}
	return filepath.Join(at, "prompt_history.jsonl"), nil
}

var grokNames = regexp.MustCompile(`[^A-Za-z0-9]+`)

func grokEmpties(home, dir string) error {
	at, err := grokFolder(home, dir)
	if at == "" {
		return err
	}
	if of, err := os.ReadDir(at); err != nil || len(of) != 0 {
		return err
	}
	if err := os.RemoveAll(filepath.Join(home, "agent-host", "projects", strings.Trim(grokNames.ReplaceAllString(dir, "-"), "-"))); err != nil {
		return err
	}
	return removeEmpty(at)
}

func init() {
	hooked["grok"] = &hooks{
		file:   ".grok/hooks/satelle.json",
		key:    "hooks",
		each:   []hook{asksOwner(runsCommands)},
		change: claudeHooks,
	}
}

var grok = adapter{
	stores: stores{
		variable: "GROK_HOME",
		folder:   ".grok",
		files: []string{"sessions/*/ID", "agent-host/sessions/ID", "agent-host/session-leases/ID.lock", "agent-host/session-writers/ID.lock",
			"agent-host/last-heads/ID.json"},
		naming:  grokLogs,
		prompts: grokPrompts,
		empties: grokEmpties,
	},
	inWords: true,
	apart:   true,
	told: func(s session) string {
		if !s.reader {
			return ""
		}
		return fmt.Sprintf(grokTold, grokFinds(s), strings.Join(s.folders(), ", "))
	},
	markers: []string{"GROK_SESSION_ID"},
	sets:    []string{"GROK_RESPECT_GITIGNORE=0", "GROK_LOGIN_ENV=false"},
	levels:  []string{"low", "medium", "high", "xhigh", "max"},
	install: "curl -fsSL https://x.ai/cli/install.sh | bash",
	signIn:  "grok login",
	hello:   func(model string) string { return "grok --model " + word(model) + " -p hello" },
	records: grokTrusts,
	args: func(s session) []string {
		tools := []string{"read_file", "grep", "list_dir"}
		if len(s.writes) != 0 {
			tools = append(tools, "search_replace", "write")
		}
		if len(s.commands) != 0 {
			tools = append(tools, "run_terminal_cmd")
		}
		if s.reader {
			tools = []string{"run_terminal_cmd"}
		}
		args := slices.Concat([]string{"--cwd", s.dir, "--session-id", s.id}, s.option("--model", s.model), s.option("--reasoning-effort", s.effort), []string{
			"--output-format", "streaming-messages-json", "--permission-mode", s.mode("dontAsk", "dontAsk", "auto"),
			"--no-subagents", "--no-memory", "--no-plan", "--disable-web-search", "--verbatim",
			"--tools", strings.Join(tools, ","), "--deny", "MCPTool",
		})
		for _, rule := range s.rules([]string{"Edit", "Write"}, "./", "Bash") {
			args = append(args, "--allow", rule)
		}
		if s.reader {
			args = append(args, grokRunning(grokFinds(s), s.reads, s.notes)...)
		} else {
			for _, folder := range []string{s.facts, s.repositories, s.attached} {
				if folder != "" {
					args = append(args, "--allow", "Read("+folder+"/**)")
				}
			}
		}
		return append(args, "--prompt-file", s.file)
	},
	goesOn: func(args []string, _, file, _ string) ([]string, string) {
		args = resuming(args)
		args[slices.Index(args, "--prompt-file")+1] = file
		return args, ""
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
