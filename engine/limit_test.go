package engine

import (
	"context"
	"slices"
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
