package engine

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func atLimit(w *world, how time.Duration) Report {
	return Report{Verdict: Cannot, Reason: "the account is at its limit", Limit: &Limit{Account: Account{Program: "p", Model: "m"}, Until: w.now().Add(how), Named: true}}
}

func limits(w *world, spare string) func(Action) (Author, error) {
	return func(a Action) (Author, error) {
		_, state := w.fold()
		if !w.now().Before(state.Limits[Account{a.Agent, "p", "m"}].Until) {
			return Author{Session: newSession(w), Family: "first", Agent: a.Agent, Model: "m"}, nil
		}
		if spare == "" {
			return Author{}, Waits(a.Agent + " is at its limit")
		}
		return Author{Session: newSession(w), Family: "spare", Agent: spare, Model: "n", For: a.Agent, Reason: "for " + a.Agent}, nil
	}
}

func byActor(w *world) fake {
	return func(ctx context.Context, a Action) Report {
		r := w.agent(ctx, a)
		r.Family = a.Family
		return r
	}
}

func newSession(w *world) string {
	id, err := w.newID()
	w.must(err)
	return "of " + id
}

func TestAC2AnAttemptThatEndsAtALimitIsNoRoundAndIsGivenToTheFallbackAtOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, edited(t, "delivery.toml", "fail = \"code\"\nhold = { rounds = 3, to = \"blocked\" }\n\n[steps.unit-tests]",
		"fail = \"code\"\nhold = { rounds = 1, to = \"blocked\" }\n\n[steps.unit-tests]")))
	w.create("sto_1", Created{})
	w.loop.Author = limits(w, "spare")
	w.loop.Runners[KindAgent] = byActor(w)
	w.reports["coder"] = []Report{atLimit(w, 1000*time.Hour)}
	w.until("sto_1", "done")
	var coders []Action
	for _, a := range w.seen {
		if a.Kind == KindAgent && a.Skill == "coder" {
			coders = append(coders, a)
		}
	}
	if len(coders) != 2 || coders[0].Agent != "coder" || coders[1].Agent != "spare" || !slices.Equal(coders[0].Writes, coders[1].Writes) ||
		!slices.Equal(coders[0].Commands, coders[1].Commands) || !slices.Equal(coders[0].Evidence, coders[1].Evidence) {
		t.Fatalf("%+v", coders)
	}
	if it := w.item("sto_1"); !slices.Equal(it.Families, []string{"spare"}) {
		t.Fatalf("the work is by the families %v", it.Families)
	}
}

func TestAC6WhoeverLeftWorkWhenItsLimitCameIsAnAuthorToo(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.loop.Author = limits(w, "spare")
	run := byActor(w)
	w.loop.Runners[KindAgent] = fake(func(ctx context.Context, a Action) Report {
		if a.Agent == "coder" {
			w.write(a.Item, "half.txt", "half of it")
			return atLimit(w, 1000*time.Hour)
		}
		return run(ctx, a)
	})
	w.until("sto_1", "done")
	if it := w.item("sto_1"); !slices.Contains(it.Families, "first") || !slices.Contains(it.Families, "spare") {
		t.Fatalf("the work is by the families %v", it.Families)
	}
}

func TestAC7TheTimeThatAnItemWaitsForAnAgentIsNotOfItsStep(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, edited(t, "delivery.toml", "gates = [\"plan-review\"]", "gates = [\"plan-review\"]\nlimit = \"1h\"")))
	w.create("sto_1", Created{})
	w.loop.Author = limits(w, "")
	w.reports["plan-review"] = []Report{atLimit(w, 5*time.Hour)}
	w.settle()
	w.pass(4 * time.Hour)
	w.settle()
	it := w.item("sto_1")
	if it.Step != "plan" || len(it.Open) != 0 || len(it.Waiting) != 1 {
		t.Fatalf("it is at %s with %v open\n%s", it.Step, it.Open, w.history("sto_1"))
	}
	waited := 0
	events, _ := w.store.Read(0)
	for _, e := range events {
		if e.Operation == OpWaited {
			waited++
		}
	}
	if waited != 1 {
		t.Fatalf("the wait was recorded %d times", waited)
	}
	w.pass(2 * time.Hour)
	w.until("sto_1", "done")
}

func TestAC3ALimitWithATimeOfItsProgramIsNotReplacedByOneWithout(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	start := w.now()
	account := Account{"coder", "p", "m"}
	for _, c := range []struct {
		name  string
		pass  time.Duration
		model string
		until time.Duration
		named bool
		want  time.Duration
	}{
		{"no time is named", 0, "m", 2 * time.Hour, false, 2 * time.Hour},
		{"a time is named", 0, "m", time.Hour, true, time.Hour},
		{"a late session names none", 0, "m", 5 * time.Minute, false, time.Hour},
		{"a late session names none and would wait longer", 0, "m", 3 * time.Hour, false, time.Hour},
		{"a late session names an earlier time", 0, "m", 30 * time.Minute, true, time.Hour},
		{"a late session of another model", 0, "old", 5 * time.Hour, true, time.Hour},
		{"a later time is named", 0, "m", 90 * time.Minute, true, 90 * time.Minute},
		{"the named time is over", 2 * time.Hour, "m", 3 * time.Hour, false, 3 * time.Hour},
	} {
		w.pass(c.pass)
		limit := Limit{Account: Account{"coder", "p", c.model}, Until: start.Add(c.until), Named: c.named}
		w.must(w.book.limited(Result{Item: "sto_1", Report: Report{Verdict: Cannot, Limit: &limit}}, satelle))
		_, state := w.fold()
		if got := state.Limits[account].Until; !got.Equal(start.Add(c.want)) {
			t.Errorf("%s: it is at its limit for %s", c.name, got.Sub(start))
		}
	}
}

func TestAnAnswerEndsALimitInTheLedgerAndALaterOneBeginsAnew(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	start := w.now()
	coder, other := Account{"coder", "p", "m"}, Account{"coder", "p", "old"}
	session := func(of Account, until time.Duration) {
		limit := Limit{Account: of, Until: start.Add(until), Named: true}
		w.must(w.book.limited(Result{Item: "sto_1", Report: Report{Verdict: Cannot, Limit: &limit}}, satelle))
	}
	said := func(until time.Duration) {
		w.must(w.book.Note(OpLimitSaid, "", LimitSaid{AtMachine: AtMachine{Account: coder}, Until: start.Add(until), Named: true}, satelle))
	}
	is := func(when string, of Account, want time.Duration) {
		t.Helper()
		_, state := w.fold()
		got, stands := state.Limits[of]
		if stands != (want != 0) || stands && !got.Until.Equal(start.Add(want)) {
			t.Errorf("%s the limit of %v is %+v", when, of, got)
		}
	}
	session(coder, 2*time.Hour)
	session(other, time.Hour)
	said(time.Hour)
	is("after an earlier end", coder, 2*time.Hour)
	said(3 * time.Hour)
	is("after a later end", coder, 3*time.Hour)
	w.must(w.book.Note(OpLimitAsked, "", AtMachine{Account: coder, ID: 2}, satelle))
	is("after a question", coder, 3*time.Hour)
	w.must(w.book.Note(OpLimitEnded, "", AtMachine{Account: coder, ID: 2}, satelle))
	is("after the answer", coder, 0)
	is("after the answer", other, time.Hour)
	session(coder, 90*time.Minute)
	is("after a new limit", coder, 90*time.Minute)
	_, state := w.fold()
	if p := state.Probes[coder]; p.Asked != 0 || p.Ended == 0 || p.Said <= p.Ended || p.ID != 2 {
		t.Errorf("of the questions this is known: %+v", p)
	}
	events, err := w.store.Read(0)
	w.must(err)
	goesOnFrom(t, events, w.now(), len(events)-3, len(events)-1)
}

func TestAC7TheWaitForAPlaceAfterTheLimitIsOfTheStep(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, edited(t, "delivery.toml", "gates = [\"plan-review\"]", "gates = [\"plan-review\"]\nlimit = \"1h\"")))
	w.create("sto_1", Created{})
	w.loop.Author = limits(w, "")
	w.reports["plan-review"] = []Report{atLimit(w, 5*time.Hour)}
	w.settle()
	began := w.item("sto_1").Began
	w.loop.Take = w.takes(func(Action) (bool, bool) { return false, true })
	w.pass(5 * time.Hour)
	w.settle()
	it := w.item("sto_1")
	if shift := it.Began.Sub(began); it.Step != "plan" || len(it.Waiting) != 0 || shift < 4*time.Hour || shift > 5*time.Hour+time.Minute {
		t.Fatalf("it is at %s, waits for %v and began %s later\n%s", it.Step, it.Waiting, shift, w.history("sto_1"))
	}
	w.pass(30 * time.Minute)
	w.settle()
	if it := w.item("sto_1"); it.Step != "plan" {
		t.Fatalf("it is at %s before the limit of the step\n%s", it.Step, w.history("sto_1"))
	}
	w.pass(time.Hour)
	w.settle()
	if it := w.item("sto_1"); it.Step != "blocked" {
		t.Fatalf("it is at %s after the limit of the step\n%s", it.Step, w.history("sto_1"))
	}
}

func TestAC7AWaitThatBeganBeforeTheStepDidIsCountedFromTheStep(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	it := Item{Waited: start, Began: start.Add(time.Hour), Waiting: map[string]bool{"": true}}
	it.resume(start.Add(3 * time.Hour))
	if want := start.Add(3 * time.Hour); !it.Began.Equal(want) || it.Waiting != nil {
		t.Fatalf("it began at %s, not %s", it.Began, want)
	}
}

const planGates = "gates = [\"plan-review\"]"

func waited(w *world, gate string) (n int) {
	events, _ := w.store.Read(0)
	for _, e := range events {
		if e.Operation == OpWaited {
			w.must(with(e, func(a Action) {
				if a.Gate == gate {
					n++
				}
			}))
		}
	}
	return n
}

func (w *world) after(d time.Duration, step string) {
	w.t.Helper()
	w.pass(d)
	w.settle()
	w.settle()
	w.at("sto_1", step)
}

func (w *world) stuck(why string) {
	w.t.Helper()
	it := w.item("sto_1")
	if it.Last.Cause != CauseStuck || !strings.Contains(it.Last.Reason, why) {
		w.t.Fatalf("it moved by %s: %s", it.Last.Cause, it.Last.Reason)
	}
}

func awaiting(t *testing.T, changes ...string) *world {
	t.Helper()
	w := newWorld(t, loaded(t, edited(t, changes...)))
	w.create("sto_1", Created{})
	w.loop.Author = limits(w, "")
	return w
}

func TestAC1AStepEndsAsStuckWhenItsAgentStaysAtItsLimit(t *testing.T) {
	t.Parallel()
	w := awaiting(t, "delivery.toml", planGates, planGates+"\nagent_wait = \"30m\"")
	w.reports["plan"] = []Report{atLimit(w, 5*time.Hour)}
	w.after(0, "plan")
	w.after(29*time.Minute, "plan")
	w.after(2*time.Minute, "blocked")
	w.stuck("agent planner was at its limit for longer than the 30m0s that agent_wait allows")
}

func TestAC1TheWaitsOfAGateAreAddedUp(t *testing.T) {
	t.Parallel()
	w := awaiting(t, "factory.toml", "review = \"plan-review\"", "review = \"plan-review\"\nagent_wait = \"30m\"")
	sessions := 0
	w.loop.Runners[KindCold] = fake(func(context.Context, Action) Report {
		sessions++
		if sessions == 1 {
			return atLimit(w, 20*time.Minute)
		}
		w.pass(40 * time.Minute)
		return atLimit(w, 5*time.Hour)
	})
	w.after(0, "plan")
	w.after(20*time.Minute, "plan")
	if sessions != 2 {
		t.Fatalf("the gate was asked %d times", sessions)
	}
	w.after(9*time.Minute, "plan")
	w.after(2*time.Minute, "blocked")
	w.stuck("agent reviewer was at its limit for longer than the 30m0s that agent_wait allows")
}

func TestAC1TheWaitOfAStepCoversItsWorkAndItsGates(t *testing.T) {
	t.Parallel()
	w := awaiting(t, "delivery.toml", planGates, planGates+"\nagent_wait = \"30m\"")
	w.reports["plan"] = []Report{atLimit(w, 20*time.Minute)}
	w.reports["plan-review"] = []Report{atLimit(w, 5*time.Hour)}
	w.after(0, "plan")
	w.after(20*time.Minute, "plan")
	if n := waited(w, "plan-review"); n != 1 {
		t.Fatalf("the gate was awaited %d times", n)
	}
	w.after(9*time.Minute, "plan")
	w.after(2*time.Minute, "blocked")
	w.stuck("agent reviewer was at its limit")
}

func either(w *world, limited ...string) {
	w.loop.Runners[KindCold] = fake(func(ctx context.Context, a Action) Report {
		if a.Agent == "reviewer" || slices.Contains(limited, a.Gate) {
			return atLimit(w, 50*time.Hour)
		}
		return w.cold(ctx, a)
	})
}

const (
	oneReader  = "review = \"plan-review\"\nagents = [\"reviewer\"]"
	twoReaders = "review = \"plan-review\"\nagents = [\"reviewer\", \"second\"]\ncombine = \"any\""
)

func TestAC1AnotherAgentOfTheGateCanStillPassIt(t *testing.T) {
	t.Parallel()
	w := awaiting(t, "factory.toml", oneReader, twoReaders+"\nagent_wait = \"30m\"")
	either(w)
	w.after(0, "plan")
	w.after(29*time.Minute, "plan")
	w.after(2*time.Minute, "approval")
	if n := waited(w, "plan-review"); n != 1 {
		t.Fatalf("the gate was awaited %d times", n)
	}
}

func TestAC1AnAgentThatWasNotAwaitedIsStillAsked(t *testing.T) {
	t.Parallel()
	for name, limited := range map[string][]string{"approval": nil, "blocked": {"facts"}} {
		w := awaiting(t, "factory.toml", oneReader, twoReaders,
			"factory.toml", "review = \"fact-check\"\nagents = [\"reviewer\"]", "review = \"fact-check\"\nagents = [\"second\"]",
			"delivery.toml", planGates, "gates = [\"plan-review\", \"facts\"]\nagent_wait = \"30m\"")
		either(w, limited...)
		w.after(0, "plan")
		w.after(29*time.Minute, "plan")
		w.after(2*time.Minute, name)
		if tries := waited(w, "facts"); tries != len(limited) {
			t.Fatalf("the next gate was awaited %d times", tries)
		}
	}
}

func TestAC1AGateOfARouteCountsAnewForEachMove(t *testing.T) {
	t.Parallel()
	w := awaiting(t, "factory.toml", "review = \"cancel-review\"", "review = \"cancel-review\"\nagent_wait = \"30m\"")
	w.must(w.book.Move("sto_1", "blocked", "", "set aside", owner))
	w.reports["cancel-review"] = []Report{atLimit(w, 50*time.Hour)}
	for n := 1; n <= 2; n++ {
		w.must(w.book.Move("sto_1", "cancelled", "", "not needed", owner))
		w.after(0, "blocked")
		w.after(29*time.Minute, "blocked")
		if it := w.item("sto_1"); it.Request == nil || waited(w, "cancel-review") != n {
			t.Fatalf("move %d is judged no more\n%s", n, w.history("sto_1"))
		}
		w.after(2*time.Minute, "blocked")
		if it := w.item("sto_1"); it.Request != nil || !strings.Contains(it.Declined, "agent reviewer was at its limit") {
			t.Fatalf("move %d is still judged: %q", n, it.Declined)
		}
	}
}

func TestAC1ADeclinedMoveLeavesNoWaitToTheStep(t *testing.T) {
	t.Parallel()
	w := awaiting(t, "delivery.toml", planGates, planGates+"\nagent_wait = \"1h\"",
		"delivery.toml", "gates = [\"cancel-review\"]", planGates,
		"factory.toml", "review = \"plan-review\"", "review = \"plan-review\"\nagent_wait = \"30m\"")
	w.reports["plan"] = []Report{atLimit(w, 50*time.Hour)}
	w.reports["plan-review"] = []Report{atLimit(w, 50*time.Hour)}
	w.after(0, "plan")
	w.after(10*time.Minute, "plan")
	w.must(w.book.Move("sto_1", "cancelled", "", "not needed", owner))
	w.after(0, "plan")
	w.after(31*time.Minute, "plan")
	it := w.item("sto_1")
	if _, charged := it.Spent[key("plan-review", 0)]; charged || it.Request != nil || it.Idle != 10*time.Minute || len(it.Waiting) != 1 || !it.Waiting[""] {
		t.Fatalf("it waits for %v, spent %v and was idle for %s\n%s", it.Waiting, it.Spent, it.Idle, w.history("sto_1"))
	}
	w.after(49*time.Minute, "plan")
	w.after(2*time.Minute, "blocked")
	w.stuck("agent planner was at its limit for longer than the 1h0m0s")
}

func TestAC2AWaitThatRanOutIsNoFailure(t *testing.T) {
	t.Parallel()
	hold := []string{"delivery.toml", planGates, planGates + "\nagent_wait = \"30m\"",
		"delivery.toml", "fail = \"plan\"\nhold = { rounds = 3,", "fail = \"plan\"\nhold = { rounds = 1,"}
	w := awaiting(t, hold...)
	w.reports["plan"] = []Report{atLimit(w, 5*time.Hour)}
	w.after(0, "plan")
	w.after(31*time.Minute, "blocked")
	w.stuck("agent planner was at its limit")
	if n := w.item("sto_1").Failures["plan"]; n != 0 {
		t.Fatalf("%d failures are counted", n)
	}
	w = awaiting(t, append(hold, "delivery.toml", "stuck = \"blocked\"\n", "")...)
	w.reports["plan"] = []Report{atLimit(w, 5*time.Hour)}
	w.after(0, "plan")
	w.after(31*time.Minute, "plan")
	if it := w.item("sto_1"); it.Failures["plan"] != 0 || !strings.Contains(it.Stay, "agent planner was at its limit") {
		t.Fatalf("it stays for %q with %d failures", it.Stay, it.Failures["plan"])
	}
}

func TestAC3AFallbackComesBeforeAgentWaitAndWithoutItTheWaitGoesOn(t *testing.T) {
	t.Parallel()
	w := awaiting(t, "delivery.toml", planGates, planGates+"\nagent_wait = \"30m\"")
	w.loop.Author = limits(w, "spare")
	w.reports["plan"] = []Report{atLimit(w, 50*time.Hour)}
	w.until("sto_1", "done")
	if n := waited(w, ""); n != 0 {
		t.Fatalf("it was awaited %d times", n)
	}
	w = awaiting(t)
	w.reports["plan"] = []Report{atLimit(w, 50*time.Hour)}
	w.after(0, "plan")
	w.after(4*time.Hour, "plan")
	if it := w.item("sto_1"); !it.Waiting[""] || it.Stay != "" {
		t.Fatalf("it waits no more\n%s", w.history("sto_1"))
	}
	text, err := json.Marshal(loaded(t, factoryDir))
	w.must(err)
	if strings.Contains(string(text), "AgentWait") {
		t.Fatal("a set without the key has another version than before")
	}
}

func TestAC4WhatIsLeftIsTheSmallerOfStepAndGate(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	minutes := func(n int) time.Duration { return time.Duration(n) * time.Minute }
	one, two := key("one", 0), key("two", 0)
	for _, c := range []struct {
		name    string
		step    int
		request bool
		gate    string
		asked   bool
		left    int
		limit   int
		set     bool
	}{
		{"the step ends first", 60, false, "one", false, 30, 60, true},
		{"another gate of the group is not charged", 60, false, "two", false, 10, 30, true},
		{"only the gate has it", 0, false, "one", false, 35, 50, true},
		{"nothing is set", 0, false, "free", false, 0, 0, false},
		{"it was never awaited", 60, false, "new", false, 0, 0, false},
		{"a gate of the step during a request", 60, true, "one", false, 35, 60, true},
		{"a gate of the request", 60, true, "one", true, 38, 50, true},
	} {
		set := &Set{Workflows: map[string]Workflow{"song": {Steps: map[string]Step{"verse": {AgentWait: Duration(minutes(c.step))}}}},
			Gates: map[string]Gate{"one": {AgentWait: Duration(minutes(50))}, "two": {AgentWait: Duration(minutes(30))}, "new": {AgentWait: Duration(minutes(5))}}}
		it := &Item{Workflow: "song", Version: "v", Step: "verse", Waiting: map[string]bool{one: true}, Idle: minutes(25), Tallied: now.Add(-minutes(5)),
			Spent: map[string]time.Duration{one: minutes(10), two: minutes(20), key("free", 0): minutes(1)}, Asked: map[string]time.Duration{one: minutes(7)}}
		if c.request {
			it.Request = &Action{}
		}
		left, limit, ok := deciding(Applied{Sets: map[string]*Set{"v": set}}, State{}, now).view(it).patience(c.gate, 0, c.asked)
		if left != minutes(c.left) || limit != Duration(minutes(c.limit)) || ok != c.set {
			t.Errorf("%s: %s is left of %s, %t", c.name, left, limit, ok)
		}
	}
	for _, setting := range []string{"", "\nagent_wait = \"1h\""} {
		w := awaiting(t, "delivery.toml", planGates, planGates+setting)
		w.reports["plan"] = []Report{atLimit(w, 5*time.Hour)}
		w.after(0, "plan")
		w.pass(10 * time.Minute)
		a := w.due(KindAgent, "sto_1")[0]
		if left, ok := w.book.Left(a); ok != (setting != "") || ok && left != 50*time.Minute {
			t.Errorf("with %q: %s is left, %t", setting, left, ok)
		}
		a.Gate = "plan-review"
		if _, ok := w.book.Left(a); ok {
			t.Error("a wait is left for a gate that is not awaited")
		}
	}
}

func TestAC1AMoveThatIsAskedForWaitsForItselfAlsoWhenTheStepAwaitsTheSameGate(t *testing.T) {
	t.Parallel()
	w := awaiting(t, "delivery.toml", "gates = [\"cancel-review\"]", planGates,
		"factory.toml", "review = \"plan-review\"", "review = \"plan-review\"\nagent_wait = \"30m\"")
	w.reports["plan-review"] = []Report{atLimit(w, 50*time.Hour)}
	w.after(0, "plan")
	w.after(20*time.Minute, "plan")
	w.must(w.book.Move("sto_1", "cancelled", "", "not needed", owner))
	w.after(0, "plan")
	if n := waited(w, "plan-review"); n != 2 {
		t.Fatalf("the gate was awaited %d times\n%s", n, w.history("sto_1"))
	}
	w.after(29*time.Minute, "plan")
	if w.item("sto_1").Request == nil {
		t.Fatal("the move is judged before its own wait ran out")
	}
	w.after(2*time.Minute, "plan")
	w.after(9*time.Minute, "plan")
	w.after(2*time.Minute, "blocked")
}
