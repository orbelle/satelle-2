package gate

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// weakeningPolicy is an applied policy with two workflows: delivery
// (code -> test -> review) and substrate (propose -> validate).
func weakeningPolicy() *policy.Policy {
	p := &policy.Policy{}
	p.Mode = kernel.Enforce
	p.Members = map[string]kernel.Member{"self": {Commands: map[string]string{"test": "go test ./...", "validate": "satelle validate --rev"}}}
	p.Gates = map[string]kernel.Gate{
		"scope":    {Kind: "check", Builtin: "scope"},
		"test":     {Kind: "check", Command: "test"},
		"intent":   {Kind: "check", Builtin: "fields", Fields: []kernel.Check{{Field: "intent", Op: "matches", Value: "."}}},
		"judge":    {Kind: "judge", Skill: "review", Roster: "reviewers", Panel: 2, Combine: "all"},
		"approve":  {Kind: "approval", Role: "reviewer"},
		"validate": {Kind: "check", Command: "validate"},
	}
	p.Gates["shape"] = kernel.Gate{Kind: "check", Builtin: "fields", Shape: true}
	p.Shapes = map[string]kernel.Shape{"story": {
		Sections: []kernel.Section{
			{Heading: "Description", Required: true, Matches: "As a"},
			{Heading: "Acceptance criteria", Required: true},
		},
		Criteria: "Acceptance criteria", Criterion: "Given .* then", RequireCategory: true,
		Categories: []string{"feature", "fix"}, Tags: []string{"a", "b"},
	}}
	p.Rosters = map[string][]string{"reviewers": {"grok", "gemini"}}
	p.Workflows = map[string]kernel.Flow{
		"delivery": {Name: "delivery", Kind: "story", Start: "code", Version: 1, Stations: map[string]kernel.Station{
			"code":   {Worktree: true, Gates: []string{"shape"}, Scope: kernel.Scope{Write: []string{"src/**"}, Deny: []string{".satelle/**"}}, Next: "test"},
			"test":   {Gates: []string{"scope", "test", "intent"}, Next: "review"},
			"review": {Gates: []string{"judge", "approve"}, Next: "done"},
			"done":   {Terminal: true},
		}},
		"substrate": {Name: "substrate", Start: "propose", Version: 1, Stations: map[string]kernel.Station{
			"propose":  {Worktree: true, Scope: kernel.Scope{Write: []string{".satelle/**"}}, Next: "validate"},
			"validate": {Gates: []string{"scope", "validate"}, Next: "done"},
			"done":     {Terminal: true},
		}},
	}
	return p
}

// clonePolicy deep-copies what a test may change.
func clonePolicy(p *policy.Policy) *policy.Policy {
	c := *p
	c.Gates = map[string]kernel.Gate{}
	for k, v := range p.Gates {
		c.Gates[k] = v
	}
	c.Members = map[string]kernel.Member{}
	for k, v := range p.Members {
		v.Commands = map[string]string{}
		for n, cmd := range p.Members[k].Commands {
			v.Commands[n] = cmd
		}
		c.Members[k] = v
	}
	c.Shapes = map[string]kernel.Shape{}
	for k, v := range p.Shapes {
		v.Sections = slices.Clone(v.Sections)
		v.Categories, v.Tags = slices.Clone(v.Categories), slices.Clone(v.Tags)
		c.Shapes[k] = v
	}
	c.Workflows = map[string]kernel.Flow{}
	for k, f := range p.Workflows {
		stations := map[string]kernel.Station{}
		for n, st := range f.Stations {
			st.Gates = slices.Clone(st.Gates)
			stations[n] = st
		}
		f.Stations = stations
		c.Workflows[k] = f
	}
	return &c
}

func station(p *policy.Policy, workflow, name string, change func(*kernel.Station)) {
	f := p.Workflows[workflow]
	st := f.Stations[name]
	change(&st)
	f.Stations[name] = st
}

// AC1: each gate removed, weakened (another command, a wider scope, a
// lower threshold) or demoted (enforce to observe) is reported with
// workflow, station and gate.
func TestWeakeningsReportsRemovedWeakenedAndDemotedGates(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*policy.Policy)
		want   []string // "ID LOCATION" of each finding, in order
		text   string   // a substring of the first finding's text
	}{
		{"gate removed from a station", func(p *policy.Policy) {
			station(p, "delivery", "test", func(st *kernel.Station) { st.Gates = []string{"scope", "intent"} })
		}, []string{"gate-removed delivery/test/test"}, "removed from station delivery/test"},
		{"station removed", func(p *policy.Policy) {
			delete(p.Workflows["substrate"].Stations, "validate")
		}, []string{"gate-removed substrate/validate/scope", "gate-removed substrate/validate/validate"}, "station substrate/validate removed"},
		{"workflow removed", func(p *policy.Policy) {
			delete(p.Workflows, "substrate")
		}, []string{"gate-removed substrate/validate/scope", "gate-removed substrate/validate/validate"}, "workflow substrate removed"},
		{"station bypassed by the route", func(p *policy.Policy) {
			// test stays declared but code's next now skips it.
			station(p, "delivery", "code", func(st *kernel.Station) { st.Next = "review" })
		}, []string{"gate-removed delivery/test/scope", "gate-removed delivery/test/test", "gate-removed delivery/test/intent"}, "no longer on the workflow's route"},
		{"shape section no longer required", func(p *policy.Policy) {
			k := p.Shapes["story"]
			k.Sections[0].Required = false
			p.Shapes["story"] = k
		}, []string{"gate-weakened delivery/code/shape"}, `section "Description" no longer required`},
		{"shape section match dropped", func(p *policy.Policy) {
			k := p.Shapes["story"]
			k.Sections = k.Sections[1:]
			p.Shapes["story"] = k
		}, []string{"gate-weakened delivery/code/shape"}, `section "Description" matches "As a" -> ""`},
		{"shape criterion rule changed", func(p *policy.Policy) {
			k := p.Shapes["story"]
			k.Criterion = "."
			p.Shapes["story"] = k
		}, []string{"gate-weakened delivery/code/shape"}, `criterion "Given .* then" -> "."`},
		{"shape category list widened and tags dropped", func(p *policy.Policy) {
			k := p.Shapes["story"]
			k.Categories, k.Tags, k.RequireCategory = append(k.Categories, "chore"), nil, false
			p.Shapes["story"] = k
		}, []string{"gate-weakened delivery/code/shape"}, `require_category dropped, category "chore" allowed, tag list removed`},
		{"shape removed", func(p *policy.Policy) {
			delete(p.Shapes, "story")
		}, []string{"gate-weakened delivery/code/shape"}, `shape of kind "story" removed`},
		{"gate undeclared", func(p *policy.Policy) {
			delete(p.Gates, "validate")
		}, []string{"gate-removed substrate/validate/validate"}, "no longer declared"},
		{"narrower command", func(p *policy.Policy) {
			p.Members["self"].Commands["test"] = "go test ./kernel"
		}, []string{"gate-weakened delivery/test/test"}, `member self command test "go test ./..." -> "go test ./kernel"`},
		{"another command", func(p *policy.Policy) {
			g := p.Gates["test"]
			g.Command = "validate"
			p.Gates["test"] = g
		}, []string{"gate-weakened delivery/test/test"}, `command "test" -> "validate"`},
		{"wider scope", func(p *policy.Policy) {
			station(p, "delivery", "code", func(st *kernel.Station) {
				st.Scope = kernel.Scope{Write: []string{"src/**", "**"}}
			})
		}, []string{"gate-weakened delivery/test/scope"}, `deny ".satelle/**" removed`},
		{"lower panel", func(p *policy.Policy) {
			g := p.Gates["judge"]
			g.Panel = 1
			p.Gates["judge"] = g
		}, []string{"gate-weakened delivery/review/judge"}, "panel 2 -> 1"},
		{"field predicate dropped", func(p *policy.Policy) {
			g := p.Gates["intent"]
			g.Fields = nil
			p.Gates["intent"] = g
		}, []string{"gate-weakened delivery/test/intent"}, "field predicate on intent"},
		{"gate demoted", func(p *policy.Policy) {
			g := p.Gates["approve"]
			g.Mode = kernel.Observe
			p.Gates["approve"] = g
		}, []string{"gate-demoted delivery/review/approve"}, "demoted from enforce to observe"},
		{"station demoted", func(p *policy.Policy) {
			station(p, "substrate", "validate", func(st *kernel.Station) { st.Mode = kernel.Observe })
		}, []string{"gate-demoted substrate/validate/scope", "gate-demoted substrate/validate/validate"}, "demoted"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			applied := weakeningPolicy()
			candidate := clonePolicy(applied)
			tt.change(candidate)
			findings := Weakenings(applied, candidate)
			var got []string
			for _, f := range findings {
				got = append(got, f.ID+" "+f.Location)
			}
			if !slices.Equal(got, tt.want) || !strings.Contains(findings[0].Text, tt.text) {
				t.Fatalf("got %v, want %v; %+v", got, tt.want, findings)
			}
		})
	}
}

// AC2: a revision that changes no gate reports nothing, nor does one that
// only adds or strengthens a gate.
func TestWeakeningsReportsNothingWithoutAWeakenedGate(t *testing.T) {
	applied := weakeningPolicy()
	if got := Weakenings(applied, clonePolicy(applied)); len(got) != 0 {
		t.Fatalf("unchanged: %+v", got)
	}
	stronger := clonePolicy(applied)
	stronger.Gates["weakening"] = kernel.Gate{Kind: "check", Builtin: "weakening"}
	station(stronger, "substrate", "validate", func(st *kernel.Station) { st.Gates = append(st.Gates, "weakening") })
	g := stronger.Gates["judge"]
	g.Panel = 3
	stronger.Gates["judge"] = g
	station(stronger, "delivery", "code", func(st *kernel.Station) { st.Scope.Deny = append(st.Scope.Deny, "secrets/**") })
	k := stronger.Shapes["story"]
	k.Sections = append(k.Sections, kernel.Section{Heading: "Out of scope", Required: true})
	k.Categories, k.Tags = []string{"feature"}, []string{"a"}
	stronger.Shapes["story"] = k
	if got := Weakenings(applied, stronger); len(got) != 0 {
		t.Fatalf("added and strengthened gates: %+v", got)
	}
	observe := weakeningPolicy()
	observe.Mode = kernel.Observe
	enforce := clonePolicy(observe)
	enforce.Mode = kernel.Enforce
	if got := Weakenings(observe, enforce); len(got) != 0 {
		t.Fatalf("observe to enforce: %+v", got)
	}
}

const weakeningGates = `[gates]
scope = { kind = "check", builtin = "scope" }
validate = { kind = "check", command = "validate" }
weakening = { kind = "check", builtin = "weakening" }
`

const weakeningFlow = `name = "substrate"
kind = "story"
prefix = "sto"
version = 1
start = "propose"

[stations.propose]
worktree = true
scope.write = [".satelle/**"]
next = "validate"

[stations.validate]
gates = ["scope", "validate", "weakening"]
next = "done"

[stations.done]
terminal = true
`

// policyRepo commits a policy at base, then writes change(files) as the
// revision.
func policyRepo(t *testing.T, change func(files map[string]string)) (dir, base, revision string) {
	t.Helper()
	dir = t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.org"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	files := map[string]string{
		"satelle.toml":             "name = \"test\"\nmode = \"enforce\"\n[members.self]\norigin = \"git@example.org:t.git\"\n[members.self.commands]\nvalidate = \"satelle validate --rev\"\n",
		"gates.toml":               weakeningGates,
		"workflows/substrate.toml": weakeningFlow,
	}
	write := func() {
		for name, text := range files {
			path := filepath.Join(dir, ".satelle", name)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		run("add", "-A")
	}
	run("init", "-q", "-b", "main")
	write()
	run("commit", "-qm", "base")
	base = run("rev-parse", "HEAD")
	change(files)
	write()
	run("commit", "--allow-empty", "-qm", "revision")
	return dir, base, run("rev-parse", "HEAD")
}

// AC1, AC2: the builtin runs through Evaluate on a process item's revision
// at the validate station. It passes either way, with its report as the
// evidence: the removed gate when the revision removes one, nothing when
// it changes no gate.
func TestWeakeningBuiltinPassesWithItsReport(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(map[string]string)
		report string
	}{
		{"removes the scope gate", func(files map[string]string) {
			files["workflows/substrate.toml"] = strings.Replace(weakeningFlow, `gates = ["scope", "validate", "weakening"]`, `gates = ["validate", "weakening"]`, 1)
		}, "gate-removed substrate/validate/scope: gate scope removed from station substrate/validate\n"},
		{"changes no gate", func(files map[string]string) {
			files["skills/substrate.md"] = "a skill\n"
		}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo, base, revision := policyRepo(t, tt.change)
			applied, err := policy.Load(repo, base)
			if err != nil {
				t.Fatal(err)
			}
			it := &factory.Item{ID: "sto_1", Member: "self", Workflow: "substrate", Station: "validate"}
			f := &factory.Factory{Dir: t.TempDir()}
			results, err := Evaluate(t.Context(), f, repo, it, applied, []string{"weakening"}, base, revision, false)
			if err != nil {
				t.Fatal(err)
			}
			r := results[0]
			out, err := f.Blob(r.Output)
			if err != nil {
				t.Fatal(err)
			}
			if r.Result != "pass" || r.Exit != 0 || string(out) != tt.report || (tt.report == "") != (len(r.Findings) == 0) {
				t.Fatalf("%+v output %q", r, out)
			}
		})
	}
}

// AC5: the review station after a weakening check lists its approval gates
// as needing a conditional second approval; without a weakening check
// before it, none.
func TestSecondApprovalsFollowAWeakeningCheck(t *testing.T) {
	gates := map[string]kernel.Gate{
		"weakening": {Kind: "check", Builtin: "weakening"},
		"judge":     {Kind: "judge"},
		"approve":   {Kind: "approval", Role: "reviewer"},
	}
	flow := kernel.Flow{Start: "validate", Stations: map[string]kernel.Station{
		"validate": {Gates: []string{"weakening"}, Next: "review"},
		"review":   {Gates: []string{"judge", "approve"}, Next: "done"},
		"done":     {Terminal: true},
	}}
	if got := SecondApprovals(gates, flow, "review"); !slices.Equal(got, []string{"approve"}) {
		t.Fatalf("review: %v", got)
	}
	if got := SecondApprovals(gates, flow, "validate"); got != nil {
		t.Fatalf("validate: %v", got)
	}
	flow.Stations["validate"] = kernel.Station{Next: "review"}
	if got := SecondApprovals(gates, flow, "review"); got != nil {
		t.Fatalf("without weakening: %v", got)
	}
}
