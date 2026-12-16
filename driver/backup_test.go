package driver

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

// Story sto_d3626b04 (SPEC 22.3 decisions 3 and 4): declared backup
// agents, chained in order, stand in for a cooling agent.

const coolUntil = "2026-12-17T07:00:00Z"

func developers(names ...string) kernel.Authority {
	auth := kernel.Authority{}
	for _, n := range names {
		auth[n] = kernel.Principal{Roles: []string{"developer"}}
	}
	return auth
}

func everything([]string) bool { return true }

func quota(agents ...string) map[string]factory.Unavailable {
	out := map[string]factory.Unavailable{}
	for _, a := range agents {
		out[a] = factory.Unavailable{Agent: a, Cause: "quota", Until: coolUntil}
	}
	return out
}

func candidate(sel Selection, agent string, position int) (Candidate, bool) {
	for _, c := range sel.Candidates {
		if c.Agent == agent && c.Position == position {
			return c, true
		}
	}
	return Candidate{}, false
}

// AC2: a code station pinned to claude, with backup claude-api and claude
// cooling, launches claude-api: agent.selected records fallback, instead
// of claude, and why ("claude unavailable until T (quota)").
func TestAPinnedAgentCoolingFallsBackToItsBackup(t *testing.T) {
	p := &kernel.Process{}
	p.Agents = map[string]kernel.Agent{
		"claude":     {Family: "anthropic", Launch: []string{"claude"}, Backup: []string{"claude-api"}},
		"claude-api": {Family: "anthropic", Launch: []string{"claude-api"}, Spend: kernel.SpendPaid, Cost: "high"},
	}
	s := &factory.State{Authority: developers("claude", "claude-api")}
	st := kernel.Station{Agent: "claude", Role: "developer", Worktree: true}
	if sel := SelectCooling(p, s, "code", st, nil, everything, nil); sel.Chosen != "claude" || sel.Fallback {
		t.Fatalf("claude available: %+v", sel)
	}
	sel := SelectCooling(p, s, "code", st, nil, everything, quota("claude"))
	if sel.Chosen != "claude-api" || sel.Principal != "claude-api" || !sel.Fallback || sel.InsteadOf != "claude" || sel.Position != 1 ||
		sel.Spend != kernel.SpendPaid || !strings.HasPrefix(sel.Why, "claude unavailable until "+coolUntil+" (quota)") {
		t.Fatalf("selection: %+v", sel)
	}
	if c, ok := candidate(sel, "claude", 0); !ok || c.Dropped != "unavailable until "+coolUntil+" (quota)" {
		t.Fatalf("claude candidate: %+v", sel.Candidates)
	}
}

// AC3: a backup not suited to the station's task, below its risk, not
// installed, without a principal with the station's role, at its own
// max_parallel or cooling is dropped with that reason and the next is
// tried; with none eligible the item waits as in 01 (a quota wait).
func TestEachIneligibleBackupIsDroppedWithItsReason(t *testing.T) {
	p := &kernel.Process{}
	suited := func(cost string) kernel.Agent {
		return kernel.Agent{Family: "x", Cost: cost, SuitedTo: []string{"code"}, MaxRisk: "high"}
	}
	p.Agents = map[string]kernel.Agent{
		"a":           {Family: "x", Cost: "low", SuitedTo: []string{"code"}, MaxRisk: "high", Launch: []string{"a"}},
		"unsuited":    {Family: "x", Cost: "high", SuitedTo: []string{"plan"}, MaxRisk: "high", Launch: []string{"unsuited"}},
		"lowrisk":     {Family: "x", Cost: "high", SuitedTo: []string{"code"}, MaxRisk: "low", Launch: []string{"lowrisk"}},
		"gone":        suited("high"),
		"noprincipal": suited("high"),
		"norole":      suited("high"),
		"busy":        suited("high"),
		"cool":        suited("high"),
		"good":        suited("high"),
	}
	for name, a := range p.Agents {
		if len(a.Launch) == 0 {
			a.Launch = []string{name}
		}
		p.Agents[name] = a
	}
	a := p.Agents["a"]
	a.Backup = []string{"unsuited", "lowrisk", "gone", "noprincipal", "norole", "busy", "cool", "good"}
	p.Agents["a"] = a
	busy := p.Agents["busy"]
	busy.MaxParallel = 1
	p.Agents["busy"] = busy
	auth := developers("a", "unsuited", "lowrisk", "gone", "busy", "cool", "good")
	auth["norole"] = kernel.Principal{Roles: []string{"reviewer"}}
	s := &factory.State{Authority: auth}
	// a is pinned at a station that declares task code: its backups must
	// suit the task (the pool's own agents are TestAPoolAgentsBackups...).
	st := kernel.Station{Agent: "a", Task: "code", Risk: "medium", Role: "developer", Worktree: true}
	installed := func(argv []string) bool { return argv[0] != "gone" }
	running := map[string]int{"busy": 1}
	sel := SelectCooling(p, s, "code", st, running, installed, quota("a", "cool"))
	if sel.Chosen != "good" || !sel.Fallback || sel.InsteadOf != "a" || sel.Position != 8 {
		t.Fatalf("selection: %+v", sel)
	}
	want := map[string]string{
		"unsuited":    `not suited to task "code"`,
		"lowrisk":     "max_risk low is below the effective risk medium",
		"gone":        "not installed (gone not found)",
		"noprincipal": `no agent principal "noprincipal"`,
		"norole":      `principal "norole" lacks role developer`,
		"busy":        "at max_parallel 1",
		"cool":        "unavailable until " + coolUntil + " (quota)",
	}
	for i, name := range a.Backup[:7] {
		c, ok := candidate(sel, name, i+1)
		if !ok || c.InsteadOf != "a" || !strings.HasPrefix(c.Dropped, want[name]) {
			t.Errorf("backup %s: %+v", name, c)
		}
		if !strings.Contains(sel.Why, name+" (position "+string(rune('1'+i))+"): "+want[name]) {
			t.Errorf("why does not pass over %s: %s", name, sel.Why)
		}
	}
	// None eligible: the item waits for a reset, as in 01 (a busy backup is
	// no suited agent the item queues for).
	delete(p.Agents, "good")
	a.Backup = a.Backup[:7]
	p.Agents["a"] = a
	sel = SelectCooling(p, s, "code", st, running, installed, quota("a", "cool"))
	if reset, ok := sel.Unavailable(); sel.Chosen != "" || !ok || reset != coolUntil || !strings.HasPrefix(sel.Why, "no eligible agent (") {
		t.Fatalf("none eligible: %+v (%s %v)", sel, reset, ok)
	}
}

// AC7: [agents.a] backup = ["b", "c"] and [agents.b] backup = ["d"], a
// cooling: b is chosen at position 1; with b cooling, c at position 2 and
// agent.selected says why b was passed over; with b and c both
// ineligible d is never tried and the item waits.
func TestOnlyTheCoolingAgentsOwnListIsFollowed(t *testing.T) {
	p := &kernel.Process{}
	p.Agents = map[string]kernel.Agent{
		"a": {Family: "x", Launch: []string{"a"}, Backup: []string{"b", "c"}},
		"b": {Family: "x", Launch: []string{"b"}, Backup: []string{"d"}},
		"c": {Family: "x", Launch: []string{"c"}, Backup: []string{"a"}}, // naming each other makes no loop
		"d": {Family: "x", Launch: []string{"d"}},
	}
	s := &factory.State{Authority: developers("a", "b", "c", "d")}
	st := kernel.Station{Agent: "a", Role: "developer", Worktree: true}
	sel := SelectCooling(p, s, "code", st, nil, everything, quota("a"))
	if sel.Chosen != "b" || sel.Position != 1 || sel.InsteadOf != "a" {
		t.Fatalf("b eligible: %+v", sel)
	}
	sel = SelectCooling(p, s, "code", st, nil, everything, quota("a", "b"))
	if sel.Chosen != "c" || sel.Position != 2 || sel.InsteadOf != "a" ||
		!strings.Contains(sel.Why, "passed over b (position 1): unavailable until "+coolUntil+" (quota)") {
		t.Fatalf("b cooling: %+v", sel)
	}
	notC := func(argv []string) bool { return argv[0] != "c" }
	sel = SelectCooling(p, s, "code", st, nil, notC, quota("a", "b"))
	for _, c := range sel.Candidates {
		if c.Agent == "d" {
			t.Fatalf("d was tried: %+v", sel)
		}
	}
	if reset, ok := sel.Unavailable(); sel.Chosen != "" || !ok || reset != coolUntil || len(sel.Candidates) != 3 {
		t.Fatalf("b and c ineligible: %+v", sel)
	}
}

// AC5: an item whose performers so far are family anthropic, a workflow
// whose remaining review roster holds only family google agents, and a
// performer backup of family google: the backup is dropped as "would
// leave no reviewer of another family"; with an xai agent also declared
// on the roster it is eligible.
func TestAPerformerBackupMustKeepAReviewerOfAnotherFamily(t *testing.T) {
	p := &kernel.Process{}
	p.Agents = map[string]kernel.Agent{
		"claude":      {Family: "anthropic", Launch: []string{"claude"}, Backup: []string{"gemini-code"}},
		"gemini-code": {Family: "google", Launch: []string{"gemini-code"}},
		"gemini":      {Family: "google", Launch: []string{"gemini"}, ReadOnly: true},
		"grok":        {Family: "xai", Launch: []string{"grok"}, ReadOnly: true},
	}
	p.Gates = map[string]kernel.Gate{"review": {Kind: "judge", Roster: "code-review"}}
	p.Rosters = map[string][]string{"code-review": {"gemini"}}
	p.Workflows = map[string]kernel.Flow{"delivery": {Start: "plan", Stations: map[string]kernel.Station{
		"plan":   {Agent: "claude", Role: "developer", Worktree: true, Next: "code"},
		"code":   {Agent: "claude", Role: "developer", Worktree: true, Next: "review"},
		"review": {Gates: []string{"review"}, Next: "done", Failure: "code"},
		"done":   {Terminal: true},
	}}}
	s := &factory.State{Authority: developers("claude", "gemini-code"), Events: []factory.Event{
		{Operation: factory.OpClaim, Subject: "sto_1", Station: "plan", Actor: "claude", ActorKind: ledger.KindAgent},
	}}
	it := &factory.Item{ID: "sto_1", Workflow: "delivery", Station: "code"}
	st := p.Workflows["delivery"].Stations["code"]
	sel, _ := SelectItem(p, s, it, st, nil, everything, quota("claude"))
	c, _ := candidate(sel, "gemini-code", 1)
	if sel.Chosen != "" || !strings.HasPrefix(c.Dropped, "would leave no reviewer of another family") {
		t.Fatalf("google backup kept: %+v", sel)
	}
	p.Rosters["code-review"] = []string{"gemini", "grok"}
	if sel, _ = SelectItem(p, s, it, st, nil, everything, quota("claude")); sel.Chosen != "gemini-code" || !sel.Fallback {
		t.Fatalf("xai on the roster: %+v", sel)
	}
}

// AC3 (pool): the pool's cheapest agent cooling gives its place to its
// backups, before a costlier agent of the pool; an agent with no backups
// leaves the pool's next agent chosen, as in 01.
func TestAPoolAgentsBackupsStandInAtItsPlace(t *testing.T) {
	p := pool()
	a := p.Agents["cheap"]
	a.MaxRisk, a.Backup = "high", []string{"b"}
	p.Agents["cheap"] = a
	s := &factory.State{Authority: developers("a", "b", "cheap")}
	st := kernel.Station{Task: "code", Risk: "medium", Role: "developer", Worktree: true}
	installed := func(argv []string) bool { return argv[0] == "a" || argv[0] == "b" || argv[0] == "cheap" }
	sel := SelectCooling(p, s, "code", st, nil, installed, quota("cheap"))
	if sel.Chosen != "b" || !sel.Fallback || sel.InsteadOf != "cheap" {
		t.Fatalf("selection: %+v", sel)
	}
	a.Backup = nil
	p.Agents["cheap"] = a
	if sel = SelectCooling(p, s, "code", st, nil, installed, quota("cheap")); sel.Chosen != "a" || sel.Fallback {
		t.Fatalf("no backups: %+v", sel)
	}
}
