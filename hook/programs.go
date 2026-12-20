package hook

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const maxShellDepth = 8

func CommandPrograms(command string) []string {
	var out []string
	scanShell(command, 0, &out)
	return out
}

func addProgram(out *[]string, word string) {
	name := path.Base(strings.ReplaceAll(word, "\\", "/"))
	if name == "" || name == "." || name == "/" || slices.Contains(*out, name) {
		return
	}
	*out = append(*out, name)
}

func scanShell(src string, depth int, out *[]string) {
	if depth > maxShellDepth {
		return
	}
	var words []string
	var word strings.Builder
	inWord, skipNext := false, false
	endWord := func() {
		if !inWord {
			return
		}
		if skipNext {
			skipNext = false
		} else {
			words = append(words, word.String())
		}
		word.Reset()
		inWord = false
	}
	endCommand := func() {
		endWord()
		skipNext = false
		resolveCommand(words, depth, out)
		words = nil
	}
	nested := func(inner string) { scanShell(inner, depth+1, out) }
	rs := []rune(src)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case c == '\\':
			inWord = true
			if i+1 < len(rs) && rs[i+1] != '\n' {
				word.WriteRune(rs[i+1])
			}
			i++
		case c == '\'':
			inWord = true
			j := i + 1
			for j < len(rs) && rs[j] != '\'' {
				word.WriteRune(rs[j])
				j++
			}
			i = j
		case c == '"':
			inWord = true
			j := i + 1
			for j < len(rs) && rs[j] != '"' {
				switch {
				case rs[j] == '\\' && j+1 < len(rs):
					word.WriteRune(rs[j+1])
					j += 2
				case rs[j] == '$' && j+1 < len(rs) && rs[j+1] == '(':
					end := closingParen(rs, j+2)
					nested(string(rs[j+2 : end]))
					j = end + 1
				case rs[j] == '`':
					end := closingBacktick(rs, j+1)
					nested(string(rs[j+1 : end]))
					j = end + 1
				default:
					word.WriteRune(rs[j])
					j++
				}
			}
			i = j
		case c == '$' && i+1 < len(rs) && rs[i+1] == '(':
			inWord = true
			end := closingParen(rs, i+2)
			nested(string(rs[i+2 : end]))
			i = end
		case (c == '<' || c == '>') && i+1 < len(rs) && rs[i+1] == '(':
			end := closingParen(rs, i+2)
			nested(string(rs[i+2 : end]))
			i = end
		case c == '`':
			inWord = true
			end := closingBacktick(rs, i+1)
			nested(string(rs[i+1 : end]))
			i = end
		case c == '#' && !inWord:
			for i < len(rs) && rs[i] != '\n' {
				i++
			}
			endCommand()
		case c == '<' || c == '>':
			if inWord && isDigits(word.String()) {
				word.Reset()
				inWord = false
			}
			endWord()
			for i+1 < len(rs) && (rs[i+1] == '>' || rs[i+1] == '<' || rs[i+1] == '&' || rs[i+1] == '|') {
				i++
			}
			skipNext = true
			for i+1 < len(rs) && (rs[i+1] == ' ' || rs[i+1] == '\t') {
				i++
			}
			if i+1 < len(rs) && isDigits(string(rs[i+1])) {
				for i+1 < len(rs) && isDigits(string(rs[i+1])) {
					i++
				}
				skipNext = false
			} else if i+1 < len(rs) && rs[i+1] == '-' {
				i++
				skipNext = false
			}
		case c == ';' || c == '&' || c == '|' || c == '\n' || c == '(' || c == ')':
			endCommand()
		case c == ' ' || c == '\t' || c == '\r':
			endWord()
		default:
			inWord = true
			word.WriteRune(c)
		}
	}
	endCommand()
}

func closingParen(rs []rune, from int) int {
	depth := 1
	for j := from; j < len(rs); j++ {
		switch rs[j] {
		case '\\':
			j++
		case '\'':
			for j++; j < len(rs) && rs[j] != '\''; j++ {
			}
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return j
			}
		}
	}
	return len(rs)
}

func closingBacktick(rs []rune, from int) int {
	for j := from; j < len(rs); j++ {
		switch rs[j] {
		case '\\':
			j++
		case '`':
			return j
		}
	}
	return len(rs)
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

var shellKeywords = map[string]bool{"!": true, "{": true, "}": true, "if": true, "then": true, "else": true, "elif": true,
	"fi": true, "do": true, "done": true, "while": true, "until": true, "esac": true, "[[": true, "]]": true}

var shells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "mksh": true, "ash": true, "fish": true, "busybox": true}

var optionArgs = map[string]map[string]bool{
	"env":        {"-u": true, "--unset": true, "-C": true, "--chdir": true},
	"sudo":       {"-u": true, "-g": true, "-h": true, "-p": true, "-C": true, "-U": true, "-r": true, "-t": true, "-T": true, "-D": true},
	"doas":       {"-u": true, "-C": true},
	"exec":       {"-a": true},
	"time":       {"-f": true, "-o": true, "--format": true, "--output": true},
	"nice":       {"-n": true, "--adjustment": true},
	"ionice":     {"-c": true, "-n": true, "--class": true, "--classdata": true},
	"timeout":    {"-s": true, "-k": true, "--signal": true, "--kill-after": true},
	"stdbuf":     {"-i": true, "-o": true, "-e": true},
	"xargs":      {"-I": true, "-L": true, "-n": true, "-P": true, "-s": true, "-d": true, "-E": true, "-a": true, "--arg-file": true, "--delimiter": true, "--max-args": true, "--max-procs": true, "--replace": true},
	"setsid":     {},
	"nohup":      {},
	"command":    {},
	"builtin":    {},
	"unbuffer":   {},
	"chronic":    {},
	"caffeinate": {},
	"flock":      {"-w": true, "--timeout": true, "-E": true, "--conflict-exit-code": true},
	"watch":      {"-n": true, "--interval": true, "-d": true},
}

func resolveCommand(words []string, depth int, out *[]string) {
	for len(words) > 0 && (shellKeywords[words[0]] || isAssignment(words[0])) {
		words = words[1:]
	}
	if len(words) == 0 || depth > maxShellDepth {
		return
	}
	addProgram(out, words[0])
	name := path.Base(strings.ReplaceAll(words[0], "\\", "/"))
	args := words[1:]
	switch {
	case shells[name]:
		if name == "busybox" {
			resolveCommand(args, depth+1, out)
			return
		}
		for i, a := range args {
			if a == "-c" || (strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "c")) {
				for _, b := range args[i+1:] {
					if !strings.HasPrefix(b, "-") {
						scanShell(b, depth+1, out)
						return
					}
				}
				return
			}
		}
	case name == "eval":
		scanShell(strings.Join(args, " "), depth+1, out)
	case name == "env":
		resolveEnv(args, depth, out)
	case name == "command" && (slices.Contains(args, "-v") || slices.Contains(args, "-V")):
		return
	case name == "find":
		for i, a := range args {
			if a == "-exec" || a == "-execdir" || a == "-ok" || a == "-okdir" {
				resolveCommand(args[i+1:], depth+1, out)
			}
		}
	case name == "watch":
		scanShell(strings.Join(skipOptions(args, optionArgs[name]), " "), depth+1, out)
	case name == "timeout":
		rest := skipOptions(args, optionArgs[name])
		if len(rest) > 0 {
			rest = rest[1:]
		}
		resolveCommand(rest, depth+1, out)
	case name == "flock":
		for i, a := range args {
			if a == "-c" || a == "--command" {
				if i+1 < len(args) {
					scanShell(args[i+1], depth+1, out)
				}
				return
			}
		}
		rest := skipOptions(args, optionArgs[name])
		if len(rest) > 0 {
			rest = rest[1:]
		}
		resolveCommand(rest, depth+1, out)
	case optionArgs[name] != nil:
		resolveCommand(skipOptions(args, optionArgs[name]), depth+1, out)
	}
}

func resolveEnv(args []string, depth int, out *[]string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-S" || a == "--split-string":
			scanShell(strings.Join(args[i+1:], " "), depth+1, out)
			return
		case strings.HasPrefix(a, "--split-string="):
			scanShell(strings.Join(append([]string{strings.TrimPrefix(a, "--split-string=")}, args[i+1:]...), " "), depth+1, out)
			return
		case strings.HasPrefix(a, "-S"):
			scanShell(strings.Join(append([]string{strings.TrimPrefix(a, "-S")}, args[i+1:]...), " "), depth+1, out)
			return
		case a == "--":
			resolveCommand(args[i+1:], depth+1, out)
			return
		case optionArgs["env"][a]:
			i++
		case strings.HasPrefix(a, "-") || isAssignment(a):
		default:
			resolveCommand(args[i:], depth+1, out)
			return
		}
	}
}

func isAssignment(word string) bool {
	name, _, ok := strings.Cut(word, "=")
	if !ok || name == "" {
		return false
	}
	for i, r := range name {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

func skipOptions(args []string, withArg map[string]bool) []string {
	for len(args) > 0 {
		a := args[0]
		switch {
		case a == "--":
			return args[1:]
		case isAssignment(a):
			args = args[1:]
		case len(a) > 1 && strings.HasPrefix(a, "-"):
			if withArg[a] && len(args) > 1 {
				args = args[2:]
			} else {
				args = args[1:]
			}
		default:
			return args
		}
	}
	return args
}

const RuleMemberProgram = "member-program"

type ProgramRefusal struct {
	Program, Owner, Member, Workflow string
	Orchestrator                     bool
}

func (r ProgramRefusal) route() string {
	if r.Workflow == "" {
		return fmt.Sprintf("a story of member %s", r.Owner)
	}
	return fmt.Sprintf("a story of member %s on its workflow %s", r.Owner, r.Workflow)
}

func (r ProgramRefusal) Reason() string {
	if r.Orchestrator {
		return fmt.Sprintf("%s is declared by member %s (members.%s.programs), so only that member's sessions run it, and the orchestrator performs no station's work.", r.Program, r.Owner, r.Owner)
	}
	return fmt.Sprintf("%s is declared by member %s (members.%s.programs), so only that member's sessions run it, and this session works for member %s.", r.Program, r.Owner, r.Owner, r.Member)
}

func (r ProgramRefusal) Instead() string {
	if r.Orchestrator {
		return fmt.Sprintf("route the work through member %s's workflow: raise %s, and its session runs %s.", r.Owner, r.route(), r.Program)
	}
	return fmt.Sprintf("raise %s for what needs %s, or get the information from a service that publishes it.", r.route(), r.Program)
}

func (r ProgramRefusal) Text() string {
	return fmt.Sprintf("Satelle refused this command (rule %s): %s. Why: %s Instead: %s", RuleMemberProgram, r.Program, r.Reason(), r.Instead())
}

func DecideProgram(p *policy.Policy, command, member string, orchestrator bool) *ProgramRefusal {
	if p == nil {
		return nil
	}
	for _, program := range CommandPrograms(command) {
		owner, ok := p.ProgramOwner(program)
		if !ok || (!orchestrator && owner == member) {
			continue
		}
		return &ProgramRefusal{Program: program, Owner: owner, Member: member, Workflow: p.Members[owner].DefaultWorkflow, Orchestrator: orchestrator}
	}
	return nil
}

func (h *handler) sessionMember() string {
	if h.b.Item != nil {
		return firstNonEmpty(h.b.Item.Member, "self")
	}
	state, _ := h.f.Snapshot()
	return firstNonEmpty(h.member(state), "self")
}

func (h *handler) guardProgram() ([]byte, bool, error) {
	if h.in.ToolName != "Bash" {
		return nil, false, nil
	}
	var ti toolInput
	if err := json.Unmarshal(h.in.ToolInput, &ti); err != nil || ti.Command == "" {
		return nil, false, err
	}
	pol := h.policy()
	if pol.p == nil {
		return nil, false, pol.err
	}
	if !declaresPrograms(pol.p) {
		return nil, false, nil
	}
	orchestrator := h.Orchestrator.Active()
	member := ""
	if !orchestrator {
		member = h.sessionMember()
	}
	r := DecideProgram(pol.p, ti.Command, member, orchestrator)
	if r == nil {
		return nil, false, nil
	}
	subject := h.in.SessionID
	switch {
	case h.b.Item != nil:
		subject = h.b.Item.ID
	case h.b.Leased != "":
		subject = h.b.Leased
	}
	mode, escaped := h.mode(pol.p, subject)
	evidence := map[string]any{
		"checks": []string{RuleMemberProgram}, "harness": "claude", "tool": h.in.ToolName, "rule": RuleMemberProgram,
		"program": r.Program, "owner": r.Owner, "reason": r.Reason(), "instead": r.Instead(),
		"policy": pol.rev, "mode": string(mode), "sees": "the programs a command's words run, not what a script it runs calls"}
	if orchestrator {
		evidence["orchestrator"] = true
	} else {
		evidence["member"] = member
	}
	if r.Workflow != "" {
		evidence["route"] = r.Workflow
	}
	if escaped {
		evidence["escaped"] = true
	}
	if h.b.Item != nil {
		evidence["epoch"] = h.b.Item.Lease.Epoch
	}
	op := factory.OpWouldRefuse
	if mode == kernel.Enforce {
		op = factory.OpRefused
	}
	if _, err := h.f.Observe(op, subject, evidence, false); err != nil {
		return nil, false, err
	}
	if mode == kernel.Enforce {
		return Deny(r.Text()), true, nil
	}
	return nil, false, nil
}

func declaresPrograms(p *policy.Policy) bool {
	for _, m := range p.Members {
		if len(m.Programs) != 0 {
			return true
		}
	}
	return false
}
