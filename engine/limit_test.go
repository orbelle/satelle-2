package engine

import (
	"context"
	"slices"
	"testing"
	"time"
)

func atLimit(w *world, how time.Duration) Report {
	return Report{Verdict: Cannot, Reason: "the account is at its limit", Limit: &Limit{Program: "p", Model: "m", Until: w.now().Add(how)}}
}

func limits(w *world, spare string) func(Action) (Author, error) {
	return func(a Action) (Author, error) {
		_, state := w.fold()
		if !w.now().Before(state.Limits[a.Agent].Until) {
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
