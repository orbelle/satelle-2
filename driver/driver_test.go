package driver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func pool() *kernel.Process {
	p := &kernel.Process{}
	p.Agents = map[string]kernel.Agent{
		"a":      {Family: "x", Cost: "medium", SuitedTo: []string{"code"}, MaxRisk: "high", Launch: []string{"a"}},
		"b":      {Family: "x", Cost: "medium", SuitedTo: []string{"code"}, MaxRisk: "high", Launch: []string{"b"}},
		"cheap":  {Family: "x", Cost: "low", SuitedTo: []string{"code"}, MaxRisk: "low", Launch: []string{"cheap"}},
		"gone":   {Family: "x", Cost: "low", SuitedTo: []string{"code"}, MaxRisk: "high", Launch: []string{"gone"}},
		"busy":   {Family: "x", Cost: "low", SuitedTo: []string{"code"}, MaxRisk: "high", MaxParallel: 1, Launch: []string{"busy"}},
		"judge":  {Family: "y", SuitedTo: []string{"review"}, MaxRisk: "high", Launch: []string{"judge"}},
		"person": {Family: "x", Cost: "low", SuitedTo: []string{"code"}, MaxRisk: "high", Launch: []string{"person"}},
	}
	return p
}

func TestSelectFollowsTheRule(t *testing.T) {
	p := pool()
	s := &factory.State{Authority: kernel.Authority{
		"a": {Roles: []string{"developer"}}, "b": {Roles: []string{"developer"}}, "cheap": {Roles: []string{"developer"}},
		"gone": {Roles: []string{"developer"}}, "busy": {Roles: []string{"developer"}}, "judge": {Roles: []string{"reviewer"}},
		"person": {Roles: []string{"developer"}, Person: true},
	}, Events: []factory.Event{{Sequence: 7, Operation: factory.OpSelected, Evidence: `{"chosen":"a"}`}}}
	installed := func(argv []string) bool { return argv[0] != "gone" }
	st := kernel.Station{Task: "code", Risk: "medium", Role: "developer", Worktree: true}
	sel := Select(p, s, "code", st, map[string]int{"busy": 1}, installed)
	// cheap is below the risk, gone is not installed, busy is at its limit,
	// person is a person; a and b tie on cost and a was used last.
	if sel.Chosen != "b" || !strings.Contains(sel.Why, "least recently used") {
		t.Fatalf("chose %q: %s", sel.Chosen, sel.Why)
	}
	why := map[string]string{}
	for _, c := range sel.Candidates {
		why[c.Agent] = c.Dropped
	}
	for agent, want := range map[string]string{"cheap": "max_risk", "gone": "not installed", "busy": "max_parallel", "judge": "not suited", "person": "no agent principal"} {
		if !strings.Contains(why[agent], want) {
			t.Errorf("%s dropped for %q, want %q", agent, why[agent], want)
		}
	}
	// Low risk: the cheapest eligible wins.
	if sel := Select(p, s, "code", kernel.Station{Task: "code", Role: "developer"}, nil, installed); sel.Chosen != "busy" && sel.Chosen != "cheap" {
		t.Fatalf("low risk chose %q", sel.Chosen)
	}
	// An agent's principal may be declared as agent:NAME (S10 rework):
	// selection resolves it as validation does and claims as it.
	s.Authority["agent:b"], s.Authority["agent:a"] = s.Authority["b"], s.Authority["a"]
	delete(s.Authority, "a")
	delete(s.Authority, "b")
	if sel := Select(p, s, "code", st, map[string]int{"busy": 1}, installed); sel.Chosen != "b" || sel.Principal != "agent:b" {
		t.Fatalf("agent:NAME principal: %+v", sel)
	}
	// Pinned, and a role nobody suited holds: a wait, never another agent.
	if sel := Select(p, s, "code", kernel.Station{Agent: "judge", Role: "reviewer"}, nil, installed); sel.Chosen != "judge" || sel.Why != "pinned by the station" {
		t.Fatalf("pinned: %+v", sel)
	}
	if sel := Select(p, s, "code", kernel.Station{Task: "code", Role: "planner"}, nil, installed); sel.Chosen != "" || !strings.Contains(sel.Why, "lacks role planner") {
		t.Fatalf("no role: %+v", sel)
	}
}

func TestChooseAndResolveLaunchers(t *testing.T) {
	p := &kernel.Process{}
	p.Launchers = map[string]any{"default": "hc", "fallback": "headless",
		"hc": []any{"hc", "run", "--bg", "--name", "{session}", "--cwd", "{dir}", "{launch}"}}
	set, err := p.LauncherSet()
	if err != nil {
		t.Fatal(err)
	}
	agent := kernel.Agent{Launch: []string{"claude", "-p", "{prompt}", "--settings", "{settings}"}}
	v := Vars{Prompt: "do it", Settings: "/s.json", Session: "sto_1-2", Dir: "/wt"}
	env := []string{"SATELLE_ITEM=sto_1", "SATELLE_EPOCH=2"}
	l, fb, why := Choose(set, agent, func([]string) bool { return true })
	plan := Resolve(l, agent, v, env)
	want := "hc run --bg --name sto_1-2 --cwd /wt env SATELLE_ITEM=sto_1 SATELLE_EPOCH=2 claude -p do it --settings /s.json"
	if why != "" || fb.Name != kernel.Headless || strings.Join(plan.Start, " ") != want {
		t.Fatalf("hc plan %q (%s)", plan.Start, why)
	}
	l, _, why = Choose(set, agent, func(argv []string) bool { return argv[0] != "hc" })
	if plan := Resolve(l, agent, v, env); l.Name != kernel.Headless || !strings.Contains(why, "not installed") ||
		strings.Join(plan.Start, " ") != "claude -p do it --settings /s.json" {
		t.Fatalf("fallback %q (%s)", plan.Start, why)
	}
	agent.Launcher = kernel.Headless
	if l, _, _ := Choose(set, agent, func([]string) bool { return true }); l.Name != kernel.Headless {
		t.Fatal("the agent's own launcher wins")
	}
}

func TestDetachedSessionLivesWhileItsProbeSaysSo(t *testing.T) {
	dir := t.TempDir()
	mark := filepath.Join(dir, "alive")
	plan := Plan{Launcher: "bg", Start: []string{"sh", "-c", "touch " + mark}, Alive: []string{"test", "-e", mark}}
	p, out, err := start(context.Background(), plan, dir, nil, os.Stderr, noRegister)
	if err != nil || out != started || !p.detached() || p.state(context.Background()) != live {
		t.Fatalf("started: %v %v", out, err)
	}
	os.Remove(mark)
	if p.state(context.Background()) != absent {
		t.Fatal("lives after its probe said gone")
	}
	if probe(context.Background(), []string{"sh", "-c", "exit 2"}, dir) != unknown || probe(context.Background(), []string{"/nonexistent/probe"}, dir) != unknown {
		t.Fatal("a probe that cannot tell was read as an answer")
	}
	h, out, err := start(context.Background(), Plan{Start: []string{"sh", "-c", "exit 0"}}, dir, nil, os.Stderr, noRegister)
	if err != nil || out != started || h.detached() {
		t.Fatal(err)
	}
	select {
	case <-h.exited:
	case <-time.After(10 * time.Second):
		t.Fatal("a headless session was not waited for")
	}
}

// S10 rework item 1: the fallback starts only after a definite non-start;
// a launcher that failed after handing the session over, or whose probe
// cannot tell, never gets a second session beside it; a cancelled driver
// launches nothing.
func TestLaunchFallsBackOnlyAfterADefiniteNonStart(t *testing.T) {
	dir := t.TempDir()
	writers := filepath.Join(dir, "writers")
	session := filepath.Join(dir, "session")
	fallback := Plan{Launcher: kernel.Headless, Start: []string{"sh", "-c", "echo fallback >> " + writers}}
	manager := func(script string, alive ...string) Plan {
		return Plan{Launcher: "mgr", Start: []string{"sh", "-c", script}, Alive: alive}
	}
	lines := func() []string {
		b, _ := os.ReadFile(writers)
		return strings.Fields(string(b))
	}
	for _, c := range []struct {
		name    string
		plan    Plan
		cancel  bool
		want    outcome
		writers string
		records int
	}{
		{"spawned then exited 1", manager("echo manager >> "+writers+"; touch "+session+"; exit 1", "test", "-e", session), false, started, "manager", 1},
		{"exited 1 without a session", manager("exit 1", "test", "-e", session), false, started, "fallback", 2},
		{"probe cannot tell", manager("echo manager >> "+writers+"; exit 1", "sh", "-c", "exit 2"), false, ambiguous, "manager", 1},
		{"not installed", Plan{Launcher: "mgr", Start: []string{"/nonexistent/manager"}}, false, started, "fallback", 2},
		{"cancelled", manager("echo manager >> "+writers, "test", "-e", session), true, notStarted, "", 1},
	} {
		os.Remove(writers)
		os.Remove(session)
		ctx, cancel := context.WithCancel(context.Background())
		if c.cancel {
			cancel()
		}
		records := 0
		p, used, out, err := launch(ctx, c.plan, &fallback, dir, nil, os.Stderr, func(Plan) error { records++; return nil }, noRegister)
		cancel()
		if p != nil && !p.detached() {
			<-p.exited
		}
		if out != c.want || strings.Join(lines(), ",") != c.writers || records != c.records {
			t.Errorf("%s: outcome %v via %s (%v), writers %v, %d records", c.name, out, used.Launcher, err, lines(), records)
		}
	}
}

func TestPromptUsesTheShapeAndFindings(t *testing.T) {
	pol := &policy.Policy{}
	pol.Workflows = map[string]kernel.Flow{"delivery": {Stations: map[string]kernel.Station{
		"code": {Task: "code", Risk: "medium", Worktree: true, Scope: kernel.Scope{Write: []string{"src/**"}, Deny: []string{".satelle/**"}},
			Commands: []string{"test"}, Gates: []string{"scope"}},
	}}}
	pol.Members = map[string]kernel.Member{"self": {Commands: map[string]string{"test": "go test ./..."}}}
	pol.Shapes = map[string]kernel.Shape{"story": {Criteria: "Acceptance criteria", Sections: []kernel.Section{{Heading: "Description"}, {Heading: "Acceptance criteria"}}}}
	it := &factory.Item{ID: "sto_12345678", Kind: "story", Workflow: "delivery", Member: "self", Station: "code",
		Fields:   map[string]string{"title": "Holder", "description": "As an operator, I want x.", "acceptance-criteria": "1. raw", "notes": "extra", "body": "whole body"},
		Criteria: []factory.Criterion{{ID: "AC1", Text: "Given a, when b, then c."}}, Tags: []string{"surface:cli"}, Category: "feature"}
	b := Brief{Factory: "demo", Policy: pol, Control: t.TempDir(), Item: it, Station: "code", Worktree: "/wt/sto_12345678", Situation: Rework,
		Findings: []Failure{{Gate: "unit", Findings: []factory.Finding{{ID: "TestX", Text: "boom"}}, Tail: "FAIL TestX"}}}
	out := b.Prompt()
	d, ac, notes := strings.Index(out, "### Description"), strings.Index(out, "### Acceptance criteria"), strings.Index(out, "### Notes")
	if d < 0 || ac < d || notes < ac {
		t.Fatalf("sections out of shape order:\n%s", out)
	}
	for _, want := range []string{"AC1: Given a, when b, then c.", "Category: feature. Tags: surface:cli.", "Situation: rework", "unit: TestX: boom",
		"FAIL TestX", "test: go test ./...", "\"src/**\"", "Never write \".satelle/**\"", "\"$SATELLE_BIN\" push", "first on PATH", "story/sto_12345678"} {
		if !strings.Contains(out, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	if strings.Contains(out, "1. raw") || strings.Contains(out, "whole body") {
		t.Fatalf("the raw criteria or body repeated:\n%s", out)
	}
	if b.Prompt() != out {
		t.Fatal("the prompt is not deterministic")
	}
}

func TestAC3PromptCarriesEachFailedTestAndItsLastLines(t *testing.T) {
	pol := &policy.Policy{}
	pol.Workflows = map[string]kernel.Flow{"delivery": {Stations: map[string]kernel.Station{"code": {Worktree: true, Gates: []string{"unit"}}}}}
	it := &factory.Item{ID: "sto_12345678", Kind: "story", Workflow: "delivery", Member: "self", Station: "code", Fields: map[string]string{"title": "Holder"}}
	b := Brief{Factory: "demo", Policy: pol, Control: t.TempDir(), Item: it, Station: "code", Worktree: "/wt/sto_12345678", Situation: Rework,
		Findings: []Failure{{Gate: "unit", Findings: []factory.Finding{{ID: "unit:test", Location: "example.org/m/gate", Test: "TestTimeoutAndQueue",
			Text: "TestTimeoutAndQueue failed; the last lines of its failure:\n--- FAIL: TestTimeoutAndQueue (0.41s)\n    check_test.go:66: queue"}}}}}
	out := b.Prompt()
	want := "- unit: unit:test (example.org/m/gate): TestTimeoutAndQueue failed; the last lines of its failure:\n\n```\n--- FAIL: TestTimeoutAndQueue (0.41s)\n    check_test.go:66: queue\n```"
	if !strings.Contains(out, want) {
		t.Fatalf("AC3: the prompt lacks the failed test and its lines:\n%s", out)
	}
}

// AC1, AC2: the prompt names the risk the station is dispatched at: the
// effective risk SelectItem returns, not the station's own.
func TestPromptRendersTheEffectiveRisk(t *testing.T) {
	pol := &policy.Policy{}
	pol.Workflows = map[string]kernel.Flow{"delivery": {Stations: map[string]kernel.Station{
		"code": {Task: "code", Risk: "medium", Worktree: true},
	}}}
	it := &factory.Item{ID: "sto_12345678", Kind: "story", Workflow: "delivery", Member: "self", Station: "code",
		Fields: map[string]string{"title": "Risky"}, Risk: "high"}
	_, st := SelectItem(&pol.Process, &factory.State{Items: map[string]*factory.Item{}}, it,
		pol.Workflows["delivery"].Stations["code"], map[string]int{}, nil, nil)
	if st.Risk != "high" {
		t.Fatalf("effective risk %q, want high", st.Risk)
	}
	b := Brief{Factory: "demo", Policy: pol, Control: t.TempDir(), Item: it, Station: "code", Risk: st.Risk, Worktree: "/wt/x", Situation: Fresh}
	if out := b.Prompt(); !strings.Contains(out, "- Task: code, risk high.") {
		t.Fatalf("the prompt lacks the effective risk:\n%s", out)
	}
	b.Risk = ""
	if out := b.Prompt(); !strings.Contains(out, "- Task: code, risk medium.") {
		t.Fatalf("without an effective risk the prompt lacks the station's:\n%s", out)
	}
}

func noRegister(int) error { return nil }

// S10 rework round 2 item 2: a child session cannot work before its
// process group is registered, a failed registration leaves it unstarted,
// and a session counts as stopped only when its whole group is gone (a
// worker that ignores TERM included).
func TestChildSessionsRegisterBeforeWorkingAndStopAsAGroup(t *testing.T) {
	dir := t.TempDir()
	testutil.Reap(t, dir)
	worked := filepath.Join(dir, "worked")
	plan := Plan{Launcher: kernel.Headless, Start: []string{"sh", "-c", "touch " + worked}}
	p, out, err := start(context.Background(), plan, dir, nil, os.Stderr, func(group int) error {
		// A fixed window, not a poll: a slow registration gives a session
		// that wrongly ran early the time to show it, which no condition can
		// signal (the correct outcome is that nothing happens).
		time.Sleep(200 * time.Millisecond)
		if _, err := os.Stat(worked); err == nil {
			t.Error("the session worked before its group was registered")
		}
		return errors.New("the ledger refused")
	})
	if out != notStarted || err == nil || p != nil {
		t.Fatalf("an unregistered session started: %v %v", out, err)
	}
	// A fixed window, not a poll: the assertion is that the unstarted
	// session never works, which no condition can signal.
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(worked); err == nil {
		t.Fatal("an unregistered session worked")
	}

	// A worker that ignores TERM outlives its leader.
	ready := filepath.Join(dir, "ready")
	script := "(trap '' TERM; touch " + ready + "; while :; do sleep 0.1; done) & wait"
	var group int
	p, out, err = start(context.Background(), Plan{Launcher: kernel.Headless, Start: []string{"sh", "-c", script}}, dir, nil, os.Stderr,
		func(g int) error { group = g; return nil })
	if err != nil || out != started || group != p.group {
		t.Fatalf("start: %v %v", out, err)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(ready); err == nil {
			break
		}
	}
	_ = syscall.Kill(p.group, syscall.SIGKILL) // the leader only
	<-p.exited
	if groupState(group) != live {
		t.Fatal("the group was read as gone while its worker runs")
	}
	if st := stopGroup(context.Background(), group); st != absent || groupState(group) != absent {
		t.Fatalf("the group was not stopped: %v", st)
	}
}

// S10 rework round 3 item 1: a recorded session is probed in the directory
// it was launched in, and a directory that is gone leaves it unknown.
func TestARecordedSessionIsProbedWhereItWasLaunched(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".running"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	d := &Driver{Control: t.TempDir()}
	r := &factory.Run{State: factory.RunLive, Alive: []string{"test", "-e", ".running"}, Dir: dir}
	if st := d.probeRun(context.Background(), r); st != live {
		t.Fatalf("probed elsewhere: %v", st)
	}
	for _, gone := range []string{filepath.Join(dir, "gone"), ""} {
		r.Dir = gone
		if st := d.probeRun(context.Background(), r); st != unknown {
			t.Fatalf("dir %q: %v", gone, st)
		}
	}
}

// S10 rework round 3 hardening: a sweep reads the session it supervises
// while the session's start publishes its process (run under -race).
func TestOwnedSessionsAreCopiedUnderTheLock(t *testing.T) {
	o := &owned{epoch: 1}
	d := &Driver{own: map[string]*owned{"x": o}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 5000 {
			d.publish(o, &process{}, "")
		}
	}()
	for range 5000 {
		if c, ok := d.owned("x"); !ok || c.epoch != 1 {
			t.Fatal("lost the owned session")
		} else {
			_ = c.proc
		}
	}
	<-done
}
