package kernel

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type RuleSyntax string

const (
	ClaudeSyntax RuleSyntax = "claude"
	AgySyntax    RuleSyntax = "agy"
)

type NeverEntry struct {
	Prose string   `json:"entry"`
	Rules []string `json:"-"`
	Gap   string   `json:"unenforced"`
}

var neverCoverage = []struct {
	rules *regexp.Regexp
	gap   string
}{
	{regexp.MustCompile(`^Bash\(git push (\* )?(--force|-f|--mirror|\+)`), ""},
	{regexp.MustCompile(`--admin`), "bypassing branch protection or repository policy other than by gh pr merge --admin: disabling required checks or reviews, or changing rulesets or protection settings"},
	{nil, "every production target, and every deploy no station names"},
	{regexp.MustCompile(`--delete|delete\*\)$`), "deleting a remote branch, repository, project or cloud resource other than by git push --delete, gh repo delete and the az delete commands the rules name"},
	{regexp.MustCompile(`^Read\(`), "secrets beyond .env files (credentials, tokens and private keys), and printing, writing or transmitting any secret"},
	{nil, "approving, accepting or answering on behalf of the operator or any person"},
	{regexp.MustCompile(`^Bash\(git push \* .*(main|master)\)$`), ""},
}

func NeverEntries() []NeverEntry {
	out := make([]NeverEntry, len(NeverProse))
	for i, prose := range NeverProse {
		out[i] = NeverEntry{Prose: prose, Gap: neverCoverage[i].gap}
		if re := neverCoverage[i].rules; re != nil {
			for _, rule := range NeverDeny {
				if re.MatchString(rule) {
					out[i].Rules = append(out[i].Rules, rule)
				}
			}
		}
	}
	return out
}

var agyActions = []string{"read_file", "write_file", "command", "unsandboxed", "mcp", "read_url", "execute_url", "download_url"}

func (s RuleSyntax) Render(rule string) string {
	if s != AgySyntax {
		return rule
	}
	if inner, ok := strings.CutPrefix(rule, "Bash("); ok {
		return "command(" + inner
	}
	if inner, ok := strings.CutPrefix(rule, "Read("); ok {
		return "read_file(" + inner
	}
	return rule
}

func (s RuleSyntax) claudeForm(rule string) string {
	if s != AgySyntax {
		return rule
	}
	if inner, ok := strings.CutPrefix(rule, "command("); ok {
		return "Bash(" + inner
	}
	if inner, ok := strings.CutPrefix(rule, "read_file("); ok {
		return "Read(" + inner
	}
	return rule
}

func (s RuleSyntax) NeverDeny() []string {
	out := make([]string, len(NeverDeny))
	for i, rule := range NeverDeny {
		out[i] = s.Render(rule)
	}
	return out
}

func (s RuleSyntax) NeverMatch(rule string) string {
	form := s.claudeForm(strings.TrimSpace(rule))
	tool, inner, ok := splitRule(form)
	if !ok {
		return ""
	}
	for _, deny := range NeverDeny {
		dtool, dinner, _ := splitRule(deny)
		if dtool != tool {
			continue
		}
		if tool == "Bash" && DenyMatches(deny, inner) || tool != "Bash" && (dinner == inner || globMatch(dinner, inner)) {
			return s.Render(deny)
		}
	}
	return ""
}

var ruleForm = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)(\((.*)\))?$`)

func splitRule(rule string) (tool, inner string, ok bool) {
	m := ruleForm.FindStringSubmatch(rule)
	if m == nil {
		return "", "", false
	}
	return m[1], m[3], true
}

func (s RuleSyntax) checkRule(rule string) error {
	tool, _, ok := splitRule(strings.TrimSpace(rule))
	if !ok {
		if s == AgySyntax {
			return fmt.Errorf("%q is not an agy action rule (ACTION or ACTION(PATTERN), ACTION one of %s)", rule, strings.Join(agyActions, ", "))
		}
		return fmt.Errorf("%q is not a permission rule (Tool or Tool(PATTERN), as Bash(git status))", rule)
	}
	if s != AgySyntax {
		return nil
	}
	if !slices.Contains(agyActions, tool) {
		return fmt.Errorf("%q names no agy action (one of %s)", rule, strings.Join(agyActions, ", "))
	}
	if tool == "unsandboxed" {
		return fmt.Errorf("%q is an unsandboxed(...) rule, which would let the orchestrator's commands leave agy's sandbox", rule)
	}
	return nil
}

func (h Harness) Unenforced() []NeverEntry {
	if h.Hooks {
		return nil
	}
	var out []NeverEntry
	for _, e := range NeverEntries() {
		if e.Gap != "" {
			out = append(out, e)
		}
	}
	return out
}
