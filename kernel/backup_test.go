package kernel

import (
	"slices"
	"strings"
	"testing"
)

// Story sto_d3626b04 (SPEC 22.3 decisions 3 and 4): declared backup agents.

// AC6: a backup naming an undeclared agent, or the agent itself, fails
// validation with the file and the agent; two agents naming each other
// is allowed (backups of backups are not followed, so it makes no loop).
func TestBackupsMustBeOtherDeclaredAgents(t *testing.T) {
	p := Process{}
	p.Agents = map[string]Agent{
		"a": {Backup: []string{"b", "ghost"}},
		"b": {Backup: []string{"a"}}, // a and b name each other: allowed
		"c": {Backup: []string{"c"}},
		"d": {Spend: "pricey"},
		"e": {Spend: SpendPaid},
	}
	var got []string
	for _, d := range p.diagnoseBackups() {
		got = append(got, d.String())
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{
		`.satelle/agents.toml:agents.a.backup[1]`, `agent "a" names backup "ghost", which agents.toml does not declare`,
		`.satelle/agents.toml:agents.c.backup[0]`, `agent "c" names itself as its backup`,
		`.satelle/agents.toml:agents.d.spend`, `unknown spend "pricey"`,
	} {
		if !strings.Contains(all, want) {
			t.Errorf("validate does not say %q:\n%s", want, all)
		}
	}
	if len(got) != 3 || strings.Contains(all, "agents.b.") || strings.Contains(all, "agents.e.") {
		t.Fatalf("diagnostics:\n%s", all)
	}
}

// AC1, AC7: a roster entry is followed in place by its own backups, not
// by its backups' backups; a declared entry keeps its own place.
func TestARosterEntryIsFollowedByItsBackupsInPlace(t *testing.T) {
	p := Process{}
	p.Agents = map[string]Agent{
		"gemini":      {Backup: []string{"gemini-grok", "other"}},
		"gemini-grok": {Backup: []string{"deep"}},
		"other":       {},
		"deep":        {},
	}
	entries, of := p.RosterWithBackups([]string{"gemini", "other"})
	if !slices.Equal(entries, []string{"gemini", "gemini-grok", "other"}) || of["gemini-grok"] != "gemini" || of["other"] != "" || of["deep"] != "" {
		t.Fatalf("entries %v, backup of %v", entries, of)
	}
}

// AC5: with performers so far of family anthropic and review rosters
// ahead holding only family google agents, a performer of family google
// would leave no reviewer of another family; a roster that also declares
// an xai agent keeps one.
func TestABackupMustLeaveAReviewerOfAnotherFamily(t *testing.T) {
	p := Process{}
	p.Agents = map[string]Agent{
		"claude": {Family: "anthropic"}, "gemini": {Family: "google", Backup: []string{"gemini-grok"}},
		"gemini-grok": {Family: "google"}, "grok": {Family: "xai"},
	}
	p.Gates = map[string]Gate{"review": {Kind: "judge", Roster: "code-review"}, "unit": {Kind: "check"}}
	p.Rosters = map[string][]string{"code-review": {"gemini"}}
	flow := Flow{Start: "code", Stations: map[string]Station{
		"code":   {Agent: "claude", Next: "unit"},
		"unit":   {Gates: []string{"unit"}, Next: "review", Failure: "code"},
		"review": {Gates: []string{"review"}, Next: "done", Failure: "code"},
		"done":   {Terminal: true},
	}}
	anthropic := map[string]bool{"anthropic": true}
	why := p.LostReviewer(flow, "code", anthropic, "google")
	if !strings.HasPrefix(why, "would leave no reviewer of another family") || !strings.Contains(why, "gate review at station review") {
		t.Fatalf("google backup: %q", why)
	}
	if why := p.LostReviewer(flow, "code", anthropic, "anthropic"); why != "" {
		t.Fatalf("a family already performing changes nothing: %q", why)
	}
	if why := p.LostReviewer(flow, "done", anthropic, "google"); why != "" {
		t.Fatalf("no roster ahead of done: %q", why)
	}
	p.Rosters["code-review"] = []string{"gemini", "grok"}
	if why := p.LostReviewer(flow, "code", anthropic, "google"); why != "" {
		t.Fatalf("an xai entry keeps a reviewer: %q", why)
	}
	// A roster entry's backup of another family counts in its place.
	p.Rosters["code-review"] = []string{"gemini"}
	p.Agents["gemini"] = Agent{Family: "google", Backup: []string{"grok"}}
	if why := p.LostReviewer(flow, "code", anthropic, "google"); why != "" {
		t.Fatalf("a backup in place keeps a reviewer: %q", why)
	}
}

// AC1 (story sto_3074b2b2): a declared probe must name its program first;
// an agent with a probe, or without one, is otherwise valid.
func TestAProbeMustNameItsProgram(t *testing.T) {
	p := Process{}
	p.Agents = map[string]Agent{
		"gemini": {Probe: []string{"agy", "-p", "Answer ok."}},
		"blank":  {Probe: []string{" ", "-p"}},
		"none":   {},
	}
	var got []string
	for _, d := range p.diagnoseBackups() {
		got = append(got, d.String())
	}
	all := strings.Join(got, "\n")
	if len(got) != 1 || !strings.Contains(all, ".satelle/agents.toml:agents.blank.probe") || !strings.Contains(all, `agent "blank": probe names no program`) {
		t.Fatalf("diagnostics:\n%s", all)
	}
}
