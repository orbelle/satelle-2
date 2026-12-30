package engine

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func (w *world) results(reports map[Kind]*Report) *atomic.Int32 {
	var took atomic.Int32
	w.loop.Had = func(a Action) (*Report, Action, bool) {
		w.mu.Lock()
		defer w.mu.Unlock()
		r := reports[a.Kind]
		delete(reports, a.Kind)
		if r == nil {
			return nil, Action{}, false
		}
		took.Add(1)
		return r, Action{Worker: "host 7", Session: "of host 7", Family: "far", Agent: "coder", Model: "m", MachineTags: []string{"of:then"}}, false
	}
	return &took
}

func TestAC3AResultThatIsThereIsTakenBeforeAnAuthorOrAPlaceIsAsked(t *testing.T) {
	t.Parallel()
	for name, author := range map[string]error{"its agent is at its limit": Waits("full"), "its agent is missing": refuse("it is not there"), "no place is free": nil} {
		w := timed(t)
		w.create("sto_1", Created{})
		w.loop.Author = func(Action) (Author, error) { return Author{Session: newSession(w)}, author }
		w.loop.Take = func(Action) (string, []string) { return "", nil }
		w.loop.Runners[KindAsk] = fake(func(context.Context, Action) Report { t.Error("it is asked again"); return Report{Verdict: Passed} })
		w.loop.Runners[KindCheck] = fake(func(context.Context, Action) Report { return Report{Verdict: Cannot} })
		now := Revision{ID: "r2"}
		w.results(map[Kind]*Report{KindAgent: {Verdict: Passed, Session: "of host 7", Family: "far", Now: &now, From: "one"},
			KindAsk: {Verdict: Passed, Now: &now, From: "two"}, KindCheck: {Verdict: Passed, Reason: "they agree", Now: &now, From: "three"}})
		w.loop.Revisions = fixed{&now}
		w.loop.Tags = func(string) []string { return []string{"of:now"} }
		w.settle()
		it := w.item("sto_1")
		if it.Step != "ready" || it.Revision.ID != "r2" {
			t.Fatalf("AC3: %s: it is at %s with %+v\n%s", name, it.Step, it.Revision, w.history("sto_1"))
		}
		said := w.history("sto_1")
		for _, want := range []string{`"Worker":"host 7"`, `"From":"one"`, `"From":"two"`, `"From":"three"`} {
			if !strings.Contains(said, want) {
				t.Errorf("AC3: %s: the ledger does not hold %s\n%s", name, want, said)
			}
		}
		if n := strings.Count(said, `"MachineTags":["of:then"]`); n != 4 || strings.Contains(said, "of:now") {
			t.Errorf("%s: %d events, and not the starts and the ends of both runs, hold the tags of the start that was handed over\n%s", name, n, said)
		}
		if n := strings.Count(said, OpStarted); n != 2 {
			t.Errorf("AC3: %s: %d attempts are recorded and not 2\n%s", name, n, said)
		}
	}

	w := timed(t)
	w.create("sto_1", Created{})
	now := Revision{ID: "r2"}
	w.loop.Revisions = fixed{&now}
	begun, stopped := make(chan struct{}), make(chan struct{})
	w.loop.Runners[KindAgent] = fake(func(ctx context.Context, _ Action) Report {
		close(begun)
		<-ctx.Done()
		close(stopped)
		return Report{Verdict: Cannot}
	})
	var there, waits atomic.Bool
	waits.Store(true)
	w.loop.Had = func(a Action) (*Report, Action, bool) {
		if a.Kind != KindAgent || !there.Load() {
			return nil, Action{}, waits.Load()
		}
		return &Report{Verdict: Failed, Reason: "of before", Now: &now, From: "one"}, Action{Worker: "host 7", Session: "of host 7"}, false
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	w.must(w.loop.Settle(ctx))
	select {
	case <-begun:
		t.Fatal("AC3: work whose result is still brought here is done again")
	default:
	}
	waits.Store(false)
	done := make(chan error, 1)
	go func() { done <- w.loop.Settle(ctx) }()
	<-begun
	there.Store(true)
	<-stopped
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if said := w.history("sto_1"); strings.Count(said, OpFinished) != 1 || !strings.Contains(said, "of before") || strings.Count(said, OpLapsed) != 1 {
		t.Errorf("AC3: the result does not take the place of the work that runs:\n%s", said)
	}
}

func TestAC3ANewRevisionIsNotRecordedWhileTheResultThatMadeItIsExpected(t *testing.T) {
	t.Parallel()
	w := timed(t)
	w.create("sto_1", Created{})
	was := "r1"
	w.must(w.book.Revise("sto_1", Revision{ID: was}, satelle))
	now := Revision{ID: "made there"}
	w.loop.Revisions = fixed{&now}
	w.loop.Runners[KindAgent] = fake(func(context.Context, Action) Report { t.Error("AC3: it is done again"); return Report{Verdict: Cannot} })
	there, taken := false, false
	w.loop.Had = func(a Action) (*Report, Action, bool) {
		if a.Revision.ID != was {
			return nil, Action{}, a.Revision.ID == now.ID && taken
		}
		if !there {
			return nil, Action{}, true
		}
		taken = true
		return &Report{Verdict: Passed, Now: &now, From: "one"}, Action{Worker: "host 7"}, false
	}
	w.settle()
	if it := w.item("sto_1"); it.Revision.ID != was {
		t.Fatalf("AC3: while its result is brought here it is at %q and not at %q", it.Revision.ID, was)
	}
	there = true
	w.settle()
	if said := w.history("sto_1"); w.item("sto_1").Revision.ID != now.ID || strings.Count(said, OpRevised) != 1 || strings.Count(said, OpFinished) != 1 {
		t.Errorf("AC3: the result is not taken:\n%s", said)
	}
}

type fixed struct{ at *Revision }

func (f fixed) Revision(context.Context, string) (Revision, error) { return *f.at, nil }
