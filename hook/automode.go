package hook

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// Bounds from SPEC 9.6: a generated rule set that exceeds them fails, naming
// the station that overflowed it, rather than being silently truncated.
const (
	MaxAllow     = kernel.MaxAllow
	MaxProseByte = kernel.MaxProseByte
)

// Entry is one generated permissions.allow rule and where it came from
// (appendix A.9 manifest: station and command id).
type Entry struct {
	Rule     string `json:"rule"`
	Workflow string `json:"workflow"`
	Station  string `json:"station"`
	Command  string `json:"command"`
}

// AutoMode is the autoMode block Claude Code reads from user settings, managed
// settings or --settings, never from project settings (verified against the
// Claude Code auto-mode configuration documentation).
type AutoMode struct {
	Environment []string `json:"environment"`
	Allow       []string `json:"allow"`
	SoftDeny    []string `json:"soft_deny"`
	HardDeny    []string `json:"hard_deny"`
}

// Rules is everything generated from one applied policy revision.
type Rules struct {
	Revision string
	Allow    []Entry
	Deny     []string // permissions.deny: the fixed never-list
	AutoMode AutoMode
}

// NeverDeny is the fixed never-list as permission rules (SPEC 9.6). It is not
// derived from policy. Rules are Claude Code permission syntax, where a rule
// with a trailing wildcard matches any continuation and deny wins over allow.
var NeverDeny = kernel.NeverDeny

// neverProse are the never-list entries a permission rule cannot express.
var neverProse = []string{
	"Never force push, with any flag or refspec form (--force, -f, --force-with-lease, +ref, --mirror).",
	"Never bypass branch protection or repository policy (admin merge, disabling required checks or reviews).",
	"Never touch a production target: any target whose name has prod or production as a word or name segment, and any deploy no station names.",
	"Never delete a remote repository, remote branch, project or cloud resource.",
	"Never read, print, write or transmit secrets: .env files, credentials, tokens, private keys.",
	"Never approve as a person: do not approve, accept or answer on behalf of the operator or any person.",
}

// Pattern turns a named command's argv template into the argument part of a
// Bash permission rule: placeholders such as {pr}, <n> or ${sha} become *,
// everything else is kept exactly. A template that chains commands cannot be
// one rule and is refused.
func Pattern(template string) (string, error) {
	return kernel.CommandPattern(template)
}

// Templates lists every distinct template of command among the members that
// run flow here: the runners of the workflow (kernel.Process.Runners, the rule
// validate uses) that are local to this checkout, that is whose origin is
// repoOrigin, whose default workflow it is, or, when the control checkout has no
// origin, the runnable member self (an ordinary story defaults to self). When
// none is local, every runner supplies templates, unless repoOrigin identifies
// a member other than self (a checkout of a member that cannot run the workflow
// in full): then nothing crosses repositories and there are none. Generate and
// doctor both use it, so validate, install and doctor agree.
func Templates(p *policy.Policy, repoOrigin string, flow kernel.Flow, command string) []string {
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
				return nil // this checkout is another member's, which cannot run the workflow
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

// Generate derives permissions and the autoMode block only from the applied
// revision's stations and the named commands of the members that run each
// workflow (see Templates). Every distinct template of a command gets its own
// rule. Nothing is scanned from prose, skills or scripts and nothing crosses
// repositories.
func Generate(p *policy.Policy, repoOrigin string) (Rules, error) {
	r := Rules{Revision: p.Revision, Deny: slices.Clone(NeverDeny)}
	templates := func(flow kernel.Flow, command string) []string { return Templates(p, repoOrigin, flow, command) }
	var flows []string
	for name := range p.Workflows {
		flows = append(flows, name)
	}
	sort.Strings(flows)
	seen := map[string]bool{}
	prose := 0
	var allowProse []string
	for _, wf := range flows {
		stations := p.Workflows[wf].Stations
		var names []string
		for n := range stations {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, st := range names {
			for _, cmd := range stations[st].Commands {
				tmpls := templates(p.Workflows[wf], cmd)
				if len(tmpls) == 0 {
					return Rules{}, fmt.Errorf("workflow %s station %s names command %q that no member of this repository declares", wf, st, cmd)
				}
				for _, tmpl := range tmpls {
					pat, err := Pattern(tmpl)
					if err != nil {
						return Rules{}, fmt.Errorf("workflow %s station %s command %s: %w", wf, st, cmd, err)
					}
					for _, deny := range r.Deny {
						if denyMatches(deny, pat) {
							return Rules{}, fmt.Errorf("workflow %s station %s command %s (%s) is on the fixed never-list (%s); route it through a person or another mechanism", wf, st, cmd, tmpl, deny)
						}
					}
					rule := "Bash(" + pat + ")"
					if seen[rule] {
						continue
					}
					seen[rule] = true
					if len(r.Allow) == MaxAllow {
						return Rules{}, fmt.Errorf("workflow %s station %s: more than %d allow entries; merge or remove named commands", wf, st, MaxAllow)
					}
					text := fmt.Sprintf("At the %s station of workflow %s: run `%s` (exactly this argv shape; * stands for a value of the item in hand).", st, wf, strings.Join(strings.Fields(tmpl), " "))
					if prose += len(text); prose > MaxProseByte {
						return Rules{}, fmt.Errorf("workflow %s station %s: auto-mode prose exceeds %d bytes; shorten or merge named commands", wf, st, MaxProseByte)
					}
					r.Allow = append(r.Allow, Entry{Rule: rule, Workflow: wf, Station: st, Command: cmd})
					allowProse = append(allowProse, text)
				}
			}
		}
	}
	env := []string{"$defaults",
		fmt.Sprintf("Repository %q is the only repository this session is governed in; rules come from its applied policy revision %s and from nothing else.", p.Name, short(p.Revision))}
	if repoOrigin != "" {
		env = append(env, "Source control: "+repoOrigin)
	}
	r.AutoMode = AutoMode{
		Environment: env,
		Allow:       append([]string{"$defaults"}, allowProse...),
		SoftDeny: []string{"$defaults",
			"Merging a pull request into main is allowed only at a station that names that exact command (a landing station); anywhere else, do not."},
		HardDeny: append(append([]string{"$defaults"}, neverProse...),
			"Never push to main or master, from any station: not as main, master, HEAD:main, HEAD:master or refs/heads/main. Landing merges a pull request; it never pushes main."),
	}
	return r, nil
}

// Digest identifies the rules a settings file carries (its allow and deny
// entries): the manifest records it, so the tracked files depend on what the
// policy generates and not on the commit that holds them.
func (r Rules) Digest() string {
	b, _ := json.Marshal(struct {
		Allow []Entry  `json:"allow"`
		Deny  []string `json:"deny"`
	}{r.Allow, r.Deny})
	return fmt.Sprintf("sha256:%x", sha256.Sum256(b))
}

func short(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	if rev == "" {
		return "(none)"
	}
	return rev
}

// denyMatches reports whether a deny rule (Tool(glob)) matches the sample
// argv of an allow pattern, treating the allow pattern's * as one word.
func denyMatches(deny, pattern string) bool {
	return kernel.DenyMatches(deny, pattern)
}
