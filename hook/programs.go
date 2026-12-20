package hook

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"mvdan.cc/sh/v3/syntax"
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
	_ = syntax.NewParser(syntax.Variant(syntax.LangBash)).Stmts(strings.NewReader(src), func(s *syntax.Stmt) bool {
		syntax.Walk(s, func(n syntax.Node) bool {
			switch n := n.(type) {
			case *syntax.Stmt:
				scanStmt(n, depth, out)
			case *syntax.BinaryCmd:
				scanPipeToShell(n, depth, out)
			}
			return true
		})
		return true
	})
}

func scanStmt(s *syntax.Stmt, depth int, out *[]string) {
	call, ok := s.Cmd.(*syntax.CallExpr)
	if !ok {
		return
	}
	if !resolveCommand(literals(call.Args), depth, out) {
		return
	}
	for _, r := range s.Redirs {
		if script, ok := stdinText(r); ok {
			scanShell(script, depth+1, out)
		}
	}
}

func stdinText(r *syntax.Redirect) (string, bool) {
	switch r.Op {
	case syntax.WordHdoc:
		return literal(r.Word), true
	case syntax.Hdoc, syntax.DashHdoc:
		if r.Hdoc == nil {
			return "", false
		}
		if quotedDelimiter(r.Word) {
			return rawLiteral(r.Hdoc), true
		}
		return literalIn(r.Hdoc, true), true
	}
	return "", false
}

func quotedDelimiter(w *syntax.Word) bool {
	for _, p := range w.Parts {
		if l, ok := p.(*syntax.Lit); !ok || strings.Contains(l.Value, "\\") {
			return true
		}
	}
	return false
}

func scanPipeToShell(b *syntax.BinaryCmd, depth int, out *[]string) {
	if b.Op != syntax.Pipe && b.Op != syntax.PipeAll {
		return
	}
	reader, ok := b.Y.Cmd.(*syntax.CallExpr)
	if !ok {
		return
	}
	var discard []string
	if !resolveCommand(literals(reader.Args), depth, &discard) {
		return
	}
	writer, ok := b.X.Cmd.(*syntax.CallExpr)
	if !ok {
		return
	}
	words := literals(writer.Args)
	if len(words) == 0 {
		return
	}
	switch path.Base(words[0]) {
	case "echo":
		text := strings.Join(echoOperands(words[1:]), " ")
		scanShell(text, depth+1, out)
		scanShell(interpretEscapes(text), depth+1, out)
	case "printf":
		if format, args, ok := printfOperands(words[1:]); ok {
			scanShell(printfText(format, args), depth+1, out)
		}
	case "cat":
		for _, r := range b.X.Redirs {
			if script, ok := stdinText(r); ok {
				scanShell(script, depth+1, out)
			}
		}
	}
}

func echoOperands(args []string) []string {
	for len(args) > 0 && len(args[0]) > 1 && args[0][0] == '-' && strings.Trim(args[0][1:], "neE") == "" {
		args = args[1:]
	}
	return args
}

func printfOperands(args []string) (string, []string, bool) {
	for len(args) > 0 {
		switch {
		case args[0] == "--":
			args = args[1:]
			if len(args) == 0 {
				return "", nil, false
			}
			return args[0], args[1:], true
		case args[0] == "-v" && len(args) > 1:
			args = args[2:]
		case strings.HasPrefix(args[0], "-v") && len(args[0]) > 2:
			args = args[1:]
		default:
			return args[0], args[1:], true
		}
	}
	return "", nil, false
}

func printfText(format string, args []string) string {
	var sb strings.Builder
	for {
		consumed := false
		for i := 0; i < len(format); i++ {
			c := format[i]
			if c == '\\' {
				v, n := decodeEscape(format[i:])
				sb.WriteString(v)
				i += n - 1
				continue
			}
			if c != '%' || i+1 >= len(format) {
				sb.WriteByte(c)
				continue
			}
			j := i + 1
			for j < len(format) && strings.IndexByte("-+ #0123456789.*", format[j]) >= 0 {
				j++
			}
			if j >= len(format) {
				sb.WriteString(format[i:])
				break
			}
			switch conv := format[j]; {
			case conv == '%':
				sb.WriteByte('%')
			case strings.IndexByte("sbqdiouxXfFeEgGaAc", conv) >= 0:
				arg := ""
				if len(args) > 0 {
					arg, args, consumed = args[0], args[1:], true
				}
				if conv == 'b' {
					arg = interpretEscapes(arg)
				}
				sb.WriteString(arg)
			default:
				sb.WriteString(format[i : j+1])
			}
			i = j
		}
		if !consumed || len(args) == 0 {
			return sb.String()
		}
	}
}

func decodeEscape(s string) (string, int) {
	if len(s) < 2 {
		return s, len(s)
	}
	if v, ok := simpleEscapes[s[1]]; ok {
		return v, 2
	}
	base, most, n := 0, 0, 1
	switch s[1] {
	case '0', '1', '2', '3', '4', '5', '6', '7':
		base, most = 8, 3
	case 'x':
		base, most, n = 16, 2, 2
	case 'u':
		base, most, n = 16, 4, 2
	case 'U':
		base, most, n = 16, 8, 2
	default:
		return s[:2], 2
	}
	start := n
	for n < len(s) && n-start < most && digitValue(s[n]) < base {
		n++
	}
	if n == start {
		return s[:n], n
	}
	v, _ := strconv.ParseUint(s[start:n], base, 32)
	if s[1] == 'u' || s[1] == 'U' {
		return string(rune(v)), n
	}
	return string([]byte{byte(v)}), n
}

var simpleEscapes = map[byte]string{'a': "\a", 'b': "\b", 'e': "\x1b", 'E': "\x1b", 'f': "\f", 'n': "\n", 'r': "\r",
	't': "\t", 'v': "\v", '\\': "\\", '\'': "'", '"': "\"", '?': "?"}

func digitValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return 99
}

func interpretEscapes(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var sb strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '\\' {
			sb.WriteByte(s[i])
			i++
			continue
		}
		v, n := decodeEscape(s[i:])
		sb.WriteString(v)
		i += n
	}
	return sb.String()
}

func literals(words []*syntax.Word) []string {
	out := make([]string, 0, len(words))
	for _, w := range words {
		out = append(out, literal(w))
	}
	return out
}

func literal(w *syntax.Word) string {
	return literalIn(w, false)
}

func rawLiteral(w *syntax.Word) string {
	var sb strings.Builder
	for _, p := range w.Parts {
		if l, ok := p.(*syntax.Lit); ok {
			sb.WriteString(l.Value)
		}
	}
	return sb.String()
}

func literalIn(w *syntax.Word, doubleQuoted bool) string {
	var sb strings.Builder
	writeParts(&sb, w.Parts, doubleQuoted)
	return sb.String()
}

func writeParts(sb *strings.Builder, parts []syntax.WordPart, doubleQuoted bool) {
	for _, p := range parts {
		switch p := p.(type) {
		case *syntax.Lit:
			sb.WriteString(unescape(p.Value, doubleQuoted))
		case *syntax.SglQuoted:
			if p.Dollar {
				sb.WriteString(interpretEscapes(p.Value))
			} else {
				sb.WriteString(p.Value)
			}
		case *syntax.DblQuoted:
			writeParts(sb, p.Parts, true)
		}
	}
}

func unescape(s string, doubleQuoted bool) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && (!doubleQuoted || strings.IndexByte("\"\\$`", s[i+1]) >= 0) {
			i++
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}

type optSpec struct {
	short string
	long  []string
}

type option struct{ name, value string }

func parseOptions(args []string, spec optSpec, plus bool) ([]option, []string) {
	var opts []option
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return opts, args[i+1:]
		case strings.HasPrefix(a, "--"):
			name, value, attached := strings.Cut(a[2:], "=")
			if !attached && slices.Contains(spec.long, name) && i+1 < len(args) {
				i++
				value = args[i]
			}
			opts = append(opts, option{name, value})
		case len(a) > 1 && (a[0] == '-' || plus && a[0] == '+'):
			letters := a[1:]
			for j, r := range letters {
				if !strings.ContainsRune(spec.short, r) {
					opts = append(opts, option{string(r), ""})
					continue
				}
				value := letters[j+len(string(r)):]
				if value == "" && i+1 < len(args) {
					i++
					value = args[i]
				}
				opts = append(opts, option{string(r), value})
				break
			}
		default:
			return opts, args[i:]
		}
	}
	return opts, nil
}

func hasOption(opts []option, names ...string) (string, bool) {
	for _, o := range opts {
		if slices.Contains(names, o.name) {
			return o.value, true
		}
	}
	return "", false
}

var shellKeywords = map[string]bool{"!": true, "{": true, "}": true, "if": true, "then": true, "else": true, "elif": true,
	"fi": true, "do": true, "done": true, "while": true, "until": true, "esac": true, "[[": true, "]]": true}

var shells = map[string]optSpec{
	"sh": {short: "oO", long: []string{"rcfile", "init-file"}}, "bash": {short: "oO", long: []string{"rcfile", "init-file"}},
	"zsh": {short: "oO"}, "dash": {short: "oO"}, "ksh": {short: "oO"}, "mksh": {short: "oOT"}, "ash": {short: "oO"},
	"fish": {short: "cCdDo", long: []string{"command", "init-command", "debug", "debug-output", "features", "profile", "profile-startup"}},
}

var wrappers = map[string]optSpec{
	"env":     {short: "uCSPa", long: []string{"unset", "chdir", "split-string", "argv0"}},
	"sudo":    {short: "ughpCUrtTDR", long: []string{"user", "group", "host", "prompt", "close-from", "other-user", "role", "type", "command-timeout", "chdir", "chroot"}},
	"chroot":  {long: []string{"userspec", "groups"}},
	"taskset": {},
	"chrt":    {short: "TPD", long: []string{"sched-runtime", "sched-period", "sched-deadline"}},
	"unshare": {short: "SGwR", long: []string{"setuid", "setgid", "wd", "root", "map-user", "map-group", "map-users", "map-groups", "propagation"}},
	"nsenter": {short: "tSG", long: []string{"target", "setuid", "setgid"}},
	"doas":    {short: "uC"},
	"exec":    {short: "a"},
	"time":    {short: "fo", long: []string{"format", "output"}},
	"nice":    {short: "n", long: []string{"adjustment"}},
	"ionice":  {short: "cn", long: []string{"class", "classdata"}},
	"timeout": {short: "sk", long: []string{"signal", "kill-after"}},
	"stdbuf":  {short: "ioe", long: []string{"input", "output", "error"}},
	"xargs":   {short: "ILnPsdEa", long: []string{"arg-file", "delimiter", "max-args", "max-procs", "max-chars", "max-lines", "process-slot-var"}},
	"setsid":  {}, "nohup": {}, "command": {}, "builtin": {}, "unbuffer": {}, "chronic": {},
	"caffeinate": {short: "tw"},
	"flock":      {short: "wE", long: []string{"timeout", "conflict-exit-code"}},
	"watch":      {short: "nq", long: []string{"interval", "equexit"}},
	"strace":     {short: "abeEIoOpPsSuUX"},
}

func resolveCommand(words []string, depth int, out *[]string) bool {
	for len(words) > 0 && (shellKeywords[words[0]] || isAssignment(words[0])) {
		words = words[1:]
	}
	if len(words) == 0 || depth > maxShellDepth {
		return false
	}
	addProgram(out, words[0])
	name := path.Base(strings.ReplaceAll(words[0], "\\", "/"))
	args := words[1:]
	if spec, ok := shells[name]; ok {
		return resolveShell(name, args, spec, depth, out)
	}
	switch name {
	case "busybox":
		return resolveCommand(args, depth+1, out)
	case "eval":
		if len(args) > 0 && args[0] == "--" {
			args = args[1:]
		}
		scanShell(strings.Join(args, " "), depth+1, out)
		return false
	case "su", "runuser":
		return resolveSu(args, depth, out)
	case "script":
		opts, _ := parseOptions(args, optSpec{short: "cEIOBTm", long: []string{"command", "echo", "log-in", "log-out", "log-io", "log-timing", "logging-format"}}, false)
		for _, o := range opts {
			if o.name == "c" || o.name == "command" {
				scanShell(o.value, depth+1, out)
			}
		}
		return false
	case "find":
		for i, a := range args {
			if a == "-exec" || a == "-execdir" || a == "-ok" || a == "-okdir" {
				resolveCommand(args[i+1:], depth+1, out)
			}
		}
		return false
	}
	spec, ok := wrappers[name]
	if !ok {
		return false
	}
	opts, rest := parseOptions(args, spec, false)
	if name == "env" {
		opts, rest = parseEnv(opts, rest, spec)
	}
	switch name {
	case "env":
		if split, ok := hasOption(opts, "S", "split-string"); ok {
			script := "env " + split
			for _, w := range rest {
				script += " " + shellQuote(w)
			}
			scanShell(script, depth+1, out)
			return false
		}
	case "sudo":
		if _, ok := hasOption(opts, "s", "i", "shell", "login"); ok {
			if len(rest) == 0 {
				return true
			}
			scanShell(strings.Join(rest, " "), depth+1, out)
			return false
		}
	case "command":
		if _, ok := hasOption(opts, "v", "V"); ok {
			return false
		}
	case "watch":
		if _, ok := hasOption(opts, "x", "exec"); !ok {
			scanShell(strings.Join(rest, " "), depth+1, out)
			return false
		}
	case "flock":
		rest = dropFirst(rest)
		if len(rest) > 1 && (rest[0] == "-c" || rest[0] == "--command") {
			scanShell(rest[1], depth+1, out)
			return false
		}
	case "timeout", "chroot", "chrt":
		rest = dropFirst(rest)
	case "taskset":
		if _, ok := hasOption(opts, "p", "pid"); ok {
			return false
		}
		rest = dropFirst(rest)
	}
	return resolveCommand(rest, depth+1, out)
}

func resolveSu(args []string, depth int, out *[]string) bool {
	spec := optSpec{short: "cgGswu", long: []string{"command", "session-command", "group", "supp-group", "shell", "whitelist-environment", "user"}}
	command := false
	for len(args) > 0 {
		opts, rest := parseOptions(args, spec, false)
		if _, ok := hasOption(opts, "u", "user"); ok {
			return resolveCommand(rest, depth+1, out)
		}
		for _, o := range opts {
			if o.name == "c" || o.name == "command" || o.name == "session-command" {
				command = true
				scanShell(o.value, depth+1, out)
			}
		}
		if len(rest) == 0 || len(args) > len(rest) && args[len(args)-len(rest)-1] == "--" {
			break
		}
		args = rest[1:]
	}
	return !command
}

func shellQuote(word string) string {
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

func resolveShell(name string, args []string, spec optSpec, depth int, out *[]string) bool {
	opts, operands := parseOptions(args, spec, true)
	if name == "fish" {
		for _, o := range opts {
			if o.name == "c" || o.name == "C" || o.name == "command" || o.name == "init-command" {
				scanShell(o.value, depth+1, out)
			}
		}
		_, command := hasOption(opts, "c", "command")
		return !command && len(operands) == 0
	}
	if _, command := hasOption(opts, "c"); command {
		if len(operands) > 0 {
			scanShell(operands[0], depth+1, out)
		}
		return false
	}
	_, stdin := hasOption(opts, "s")
	return stdin || len(operands) == 0
}

func parseEnv(opts []option, rest []string, spec optSpec) ([]option, []string) {
	for {
		for len(rest) > 0 && (isAssignment(rest[0]) || rest[0] == "-") {
			rest = rest[1:]
		}
		if len(rest) == 0 || len(rest[0]) < 2 || rest[0][0] != '-' {
			return opts, rest
		}
		more, after := parseOptions(rest, spec, false)
		opts, rest = append(opts, more...), after
	}
}

func dropFirst(words []string) []string {
	if len(words) == 0 {
		return words
	}
	return words[1:]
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
