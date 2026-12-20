package kernel

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

const OwnedProgramRule = "owned-program"

type Owned struct {
	Program string   `toml:"program"`
	Env     []string `toml:"env" json:",omitempty"`
	Config  []string `toml:"config" json:",omitempty"`
}

type Withheld struct {
	Env    []string
	Config []string
}

func (w Withheld) Empty() bool { return len(w.Env) == 0 && len(w.Config) == 0 }

type OwnedCall struct {
	Program string
	Owner   string
}

func (c OwnedCall) Reason(member string) string {
	who := "this session, which is bound to no member's story"
	if member != "" {
		who = "this session of member " + member
	}
	return fmt.Sprintf("%s is a program only member %s's sessions may run, and %s holds none of its credentials", c.Program, c.Owner, who)
}

func (c OwnedCall) Instead() string {
	return fmt.Sprintf("raise a story for member %s, whose sessions run %s", c.Owner, c.Program)
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func diagnoseMemberOwns(name string, m Member) []Diagnostic {
	var out []Diagnostic
	seen := map[string]bool{}
	for i, o := range m.Owns {
		at := fmt.Sprintf("members.%s.owns[%d]", name, i)
		if !ProgramName(o.Program) || strings.Contains(o.Program, "/") || seen[o.Program] {
			out = append(out, diagnostic(repoFile, at+".program", fmt.Sprintf("owned program %q is not a bare program name, or is repeated", o.Program),
				"the session guard cannot tell the program in a command", "name each program once by its bare name, such as flyctl"))
		}
		seen[o.Program] = true
		for key, vars := range map[string][]string{"env": o.Env, "config": o.Config} {
			for j, v := range vars {
				if !envName.MatchString(v) {
					out = append(out, diagnostic(repoFile, fmt.Sprintf("%s.%s[%d]", at, key, j), fmt.Sprintf("%q is not an environment variable name", v),
						"another member's sessions would keep this credential", "name the variable, such as FLY_API_TOKEN or FLY_CONFIG_DIR"))
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b Diagnostic) int { return strings.Compare(a.Location, b.Location) })
	return out
}

func (p Process) diagnoseOwnedTwice() []Diagnostic {
	var out []Diagnostic
	first := map[string]string{}
	for _, name := range names(p.Members) {
		for i, o := range p.Members[name].Owns {
			owner, taken := first[o.Program]
			switch {
			case !taken:
				first[o.Program] = name
			case owner != name:
				out = append(out, diagnostic(repoFile, fmt.Sprintf("members.%s.owns[%d].program", name, i), fmt.Sprintf("program %q is owned by members %s and %s", o.Program, owner, name),
					"a program only one member's sessions may run cannot belong to two", "declare the program on one member only"))
			}
		}
	}
	return out
}

func (p Process) OwnedPrograms() map[string]string {
	out := map[string]string{}
	for _, name := range names(p.Members) {
		for _, o := range p.Members[name].Owns {
			if _, taken := out[o.Program]; !taken && o.Program != "" {
				out[o.Program] = name
			}
		}
	}
	return out
}

func (p Process) Withheld(member string) Withheld {
	var w Withheld
	own := map[string]bool{}
	if member != "" {
		for _, o := range p.Members[member].Owns {
			for _, v := range slices.Concat(o.Env, o.Config) {
				own[v] = true
			}
		}
	}
	for _, name := range names(p.Members) {
		if name == member && member != "" {
			continue
		}
		for _, o := range p.Members[name].Owns {
			for _, v := range o.Env {
				if !own[v] && !slices.Contains(w.Env, v) {
					w.Env = append(w.Env, v)
				}
			}
			for _, v := range o.Config {
				if !own[v] && !slices.Contains(w.Config, v) {
					w.Config = append(w.Config, v)
				}
			}
		}
	}
	slices.Sort(w.Env)
	slices.Sort(w.Config)
	return w
}

func (p Process) OwnedCommand(command, member string) (OwnedCall, bool) {
	owned := p.OwnedPrograms()
	if len(owned) == 0 {
		return OwnedCall{}, false
	}
	for _, words := range CommandWords(command) {
		program, args := runs(words)
		if program == "" {
			continue
		}
		owner, ok := owned[path.Base(program)]
		if !ok || owner == member && member != "" || slices.Equal(args, []string{"--version"}) {
			continue
		}
		return OwnedCall{Program: path.Base(program), Owner: owner}, true
	}
	return OwnedCall{}, false
}

var wrapperValued = map[string]map[string]bool{
	"sudo":    {"-u": true, "-g": true, "-C": true, "-D": true, "-h": true, "-p": true, "-r": true, "-t": true, "-U": true, "-T": true, "-R": true, "--user": true, "--group": true, "--chdir": true, "--host": true, "--prompt": true, "--role": true, "--type": true, "--other-user": true, "--close-from": true, "--command-timeout": true, "--chroot": true},
	"env":     {"-u": true, "-C": true, "--unset": true, "--chdir": true},
	"exec":    {"-a": true},
	"command": {},
	"nohup":   {},
	"time":    {"-f": true, "-o": true, "--format": true, "--output": true},
	"nice":    {"-n": true, "--adjustment": true},
	"{":       {},
	"!":       {},
	"if":      {},
	"then":    {},
	"else":    {},
	"elif":    {},
	"do":      {},
	"while":   {},
	"until":   {},
}

func runs(words []string) (string, []string) {
	for len(words) > 0 {
		w := words[0]
		if shellAssign.MatchString(w) {
			words = words[1:]
			continue
		}
		valued, wrapper := wrapperValued[path.Base(w)]
		if !wrapper {
			return w, words[1:]
		}
		words = words[1:]
		for len(words) > 0 && strings.HasPrefix(words[0], "-") {
			flag := words[0]
			words = words[1:]
			if flag == "--" {
				break
			}
			if path.Base(w) == "command" && (flag == "-v" || flag == "-V") {
				return "", nil
			}
			if valued[flag] && len(words) > 0 {
				words = words[1:]
			}
		}
	}
	return "", nil
}

func CommandWords(command string) [][]string {
	var out [][]string
	var words []string
	var word strings.Builder
	inWord := false
	endWord := func() {
		if inWord {
			words = append(words, word.String())
		}
		word.Reset()
		inWord = false
	}
	endCommand := func() {
		endWord()
		if len(words) > 0 {
			out = append(out, words)
		}
		words = nil
	}
	rs := []rune(command)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case c == '\\' && i+1 < len(rs):
			i++
			if rs[i] != '\n' {
				word.WriteRune(rs[i])
				inWord = true
			}
		case c == '\'':
			inWord = true
			for i++; i < len(rs) && rs[i] != '\''; i++ {
				word.WriteRune(rs[i])
			}
		case c == '"':
			inWord = true
			for i++; i < len(rs) && rs[i] != '"'; i++ {
				switch {
				case rs[i] == '\\' && i+1 < len(rs) && strings.ContainsRune("\"\\$`", rs[i+1]):
					i++
				case rs[i] == '$' && i+1 < len(rs) && rs[i+1] == '(':
					end := closingParen(rs, i+2)
					out = append(out, CommandWords(string(rs[i+2:end]))...)
					i = end
					continue
				case rs[i] == '`':
					end := closingBacktick(rs, i+1)
					out = append(out, CommandWords(string(rs[i+1:end]))...)
					i = end
					continue
				}
				word.WriteRune(rs[i])
			}
		case c == '$' && i+1 < len(rs) && rs[i+1] == '(':
			endCommand()
			i++
		case strings.ContainsRune(";&|()`\n", c):
			endCommand()
		case c == ' ' || c == '\t':
			endWord()
		case c == '#' && !inWord:
			for i < len(rs) && rs[i] != '\n' {
				i++
			}
			endCommand()
		default:
			word.WriteRune(c)
			inWord = true
		}
	}
	endCommand()
	return out
}

func closingParen(rs []rune, from int) int {
	depth := 1
	for i := from; i < len(rs); i++ {
		switch rs[i] {
		case '\\':
			i++
		case '\'':
			for i++; i < len(rs) && rs[i] != '\''; i++ {
			}
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return len(rs)
}

func closingBacktick(rs []rune, from int) int {
	for i := from; i < len(rs); i++ {
		switch rs[i] {
		case '\\':
			i++
		case '`':
			return i
		}
	}
	return len(rs)
}
