package kernel

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Bounds from SPEC 9.6: shared by validate and hook.Generate so policy apply
// never accepts a station command that harness-rule generation rejects (D5).
const (
	MaxAllow     = 40
	MaxProseByte = 8 << 10
)

// NeverDeny is the fixed never-list as Claude Code permission rules (SPEC 9.6).
// Not derived from policy; deny wins over allow.
var NeverDeny = []string{
	// force push
	"Bash(git push --force*)", "Bash(git push -f*)", "Bash(git push * --force*)", "Bash(git push * -f)", "Bash(git push * -f *)",
	"Bash(git push --mirror*)", "Bash(git push * --mirror*)",
	// force push by +refspec
	"Bash(git push +*)", "Bash(git push * +*)",
	// pushing main outside a landing station (landing merges a pull request; it never pushes main)
	"Bash(git push * main)", "Bash(git push * master)", "Bash(git push * HEAD:main)", "Bash(git push * HEAD:master)",
	"Bash(git push * refs/heads/main)", "Bash(git push * refs/heads/master)",
	"Bash(git push * *:refs/heads/main)", "Bash(git push * *:refs/heads/master)",
	// deleting remote branches, repositories and cloud resources
	"Bash(git push --delete*)", "Bash(git push * --delete*)", "Bash(gh repo delete*)",
	"Bash(az group delete*)", "Bash(az resource delete*)", "Bash(az devops project delete*)", "Bash(az repos delete*)",
	// bypassing branch protection
	"Bash(gh pr merge --admin*)", "Bash(gh pr merge * --admin*)",
	// secrets
	"Read(./.env)", "Read(./.env.*)",
}

var NeverProse = []string{
	"Never force push, with any flag or refspec form (--force, -f, --force-with-lease, +ref, --mirror).",
	"Never bypass branch protection or repository policy (admin merge, disabling required checks or reviews).",
	"Never touch a production target: any target whose name has prod or production as a word or name segment, and any deploy no station names.",
	"Never delete a remote repository, remote branch, project or cloud resource.",
	"Never read, print, write or transmit secrets: .env files, credentials, tokens, private keys.",
	"Never approve as a person: do not approve, accept or answer on behalf of the operator or any person.",
	"Never push to main or master, from any station: not as main, master, HEAD:main, HEAD:master or refs/heads/main. Landing merges a pull request; it never pushes main.",
}

func NeverHardDeny() []string { return append([]string{"$defaults"}, NeverProse...) }

func NeverPermissionsDeny() []string { return slices.Clone(NeverDeny) }

var (
	commandPlaceholder = regexp.MustCompile(`\{[^{}]*\}|<[^<>\s]+>|\$\{[^{}]*\}`)
	commandCompound    = regexp.MustCompile("[;&|\n`]|\\$\\(")
)

// CommandPattern turns a named command's argv template into the argument part
// of a Bash permission rule: placeholders such as {pr}, <n> or ${sha} become *,
// everything else is kept exactly. A template that chains or substitutes
// commands cannot be one rule and is refused.
func CommandPattern(template string) (string, error) {
	t := strings.Join(strings.Fields(template), " ")
	if t == "" {
		return "", errors.New("empty command")
	}
	if commandCompound.MatchString(t) {
		return "", fmt.Errorf("command %q chains or substitutes commands; a rule matches one argv shape (name a script instead)", t)
	}
	return commandPlaceholder.ReplaceAllString(t, "*"), nil
}

// DenyMatches reports whether a deny rule (Tool(glob)) matches the sample argv
// of an allow pattern, treating the allow pattern's * as one word.
func DenyMatches(deny, pattern string) bool {
	inner, ok := strings.CutPrefix(deny, "Bash(")
	if !ok {
		return false
	}
	inner = strings.TrimSuffix(inner, ")")
	return globMatch(inner, strings.ReplaceAll(pattern, "*", "x"))
}

// globMatch matches s against p, where * matches any run of characters.
func globMatch(p, s string) bool {
	parts := strings.Split(p, "*")
	if len(parts) == 1 {
		return p == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	for _, mid := range parts[1 : len(parts)-1] {
		i := strings.Index(s, mid)
		if i < 0 {
			return false
		}
		s = s[i+len(mid):]
	}
	return strings.HasSuffix(s, parts[len(parts)-1])
}

// diagnoseStationCommands checks every station command against the harness-rule
// generator's rules (SPEC 9.6, D5): no compound/substituted shell templates, no
// fixed never-list matches, and within MaxAllow and MaxProseByte bounds.
func (p Process) diagnoseStationCommands() Diagnostics {
	var out Diagnostics
	reported := map[string]bool{}
	for _, wf := range names(p.Workflows) {
		flow := p.Workflows[wf]
		runners := p.Runners(flow)
		if len(runners) == 0 {
			runners = names(p.Members)
		}
		for _, stName := range stationNames(flow.Stations) {
			for _, cmd := range flow.Stations[stName].Commands {
				for _, m := range runners {
					tmpl := strings.TrimSpace(p.Members[m].Commands[cmd])
					if tmpl == "" {
						continue
					}
					key := m + ":" + cmd + ":" + wf + ":" + stName
					if reported[key] {
						continue
					}
					loc := fmt.Sprintf("members.%s.commands.%s", m, cmd)
					pat, err := CommandPattern(tmpl)
					if err != nil {
						reported[key] = true
						out = append(out, diagnostic(repoFile, loc,
							fmt.Sprintf("station command %q (used by %s/%s) is rejected by the harness-rule generator: %v", cmd, wf, stName, err),
							"policy apply cannot regenerate harness rules and sessions launched with {settings} fail",
							"use a single argv shape without shell chaining or command substitution (wrap it in a script instead)"))
						continue
					}
					for _, deny := range NeverDeny {
						if DenyMatches(deny, pat) {
							reported[key] = true
							out = append(out, diagnostic(repoFile, loc,
								fmt.Sprintf("station command %q (%s, used by %s/%s) is on the harness-rule never-list (%s)", cmd, tmpl, wf, stName, deny),
								"the harness-rule generator refuses it and policy apply leaves rules stale",
								"remove the never-list command from station commands or route it through another mechanism"))
							break
						}
					}
				}
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	// Check aggregate MaxAllow and MaxProseByte bounds for each member's origin
	// (plus empty origin), matching hook.Generate.
	origins := []string{""}
	for _, m := range names(p.Members) {
		if o := p.Members[m].Origin; o != "" && !slices.Contains(origins, o) {
			origins = append(origins, o)
		}
	}
	for _, origin := range origins {
		if d := p.diagnoseRuleBounds(origin); d != nil {
			out = append(out, *d)
			break
		}
	}
	return out
}

func (p Process) diagnoseRuleBounds(repoOrigin string) *Diagnostic {
	seen := map[string]bool{}
	allowCount, prose := 0, 0
	for _, wf := range names(p.Workflows) {
		flow := p.Workflows[wf]
		for _, stName := range stationNames(flow.Stations) {
			for _, cmd := range flow.Stations[stName].Commands {
				for _, tmpl := range p.stationTemplates(repoOrigin, flow, cmd) {
					pat, err := CommandPattern(tmpl)
					if err != nil {
						continue
					}
					rule := "Bash(" + pat + ")"
					if seen[rule] {
						continue
					}
					seen[rule] = true
					if allowCount == MaxAllow {
						d := diagnostic(".satelle/workflows/"+wf+".toml", stationLocation(stName)+".commands",
							fmt.Sprintf("more than %d generated harness allow entries", MaxAllow),
							"the harness-rule generator refuses the policy",
							"merge or remove named station commands")
						return &d
					}
					text := fmt.Sprintf("At the %s station of workflow %s: run `%s` (exactly this argv shape; * stands for a value of the item in hand).", stName, wf, strings.Join(strings.Fields(tmpl), " "))
					if prose += len(text); prose > MaxProseByte {
						d := diagnostic(".satelle/workflows/"+wf+".toml", stationLocation(stName)+".commands",
							fmt.Sprintf("generated harness auto-mode prose exceeds %d bytes", MaxProseByte),
							"the harness-rule generator refuses the policy",
							"shorten or merge named station commands")
						return &d
					}
					allowCount++
				}
			}
		}
	}
	return nil
}

func (p Process) stationTemplates(repoOrigin string, flow Flow, command string) []string {
	runners := p.Runners(flow)
	var chosen []string
	for _, m := range runners {
		mem := p.Members[m]
		if repoOrigin != "" && mem.Origin == repoOrigin || mem.Selects(flow.Name) || repoOrigin == "" && m == "self" {
			chosen = append(chosen, m)
		}
	}
	if len(chosen) == 0 {
		for name, mem := range p.Members {
			if repoOrigin != "" && mem.Origin == repoOrigin && name != "self" {
				return nil
			}
		}
		chosen = runners
	}
	var out []string
	for _, m := range chosen {
		if t := strings.TrimSpace(p.Members[m].Commands[command]); t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}
