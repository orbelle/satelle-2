package engine

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func newBranched(t *testing.T) *world {
	t.Helper()
	ends := func(carried string) Step { return Step{End: true, Carried: carried} }
	return newWorld(t, &Set{
		Workflows: map[string]Workflow{
			"song": {Name: "song", Start: "write", Steps: map[string]Step{"write": {Command: "vet", Pass: "wait"}, "wait": {Queue: "train", Pass: "sung", Fail: "write"},
				"sung": ends(""), "binned": ends("")}, Routes: []Route{{From: []string{Any}, To: "binned"}, {From: []string{"sung"}, To: "write"}}},
			"train": {Name: "train", Start: "merge", Steps: map[string]Step{"merge": {Command: "vet", Pass: "out"}, "out": ends("pass"), "gone": ends("queue")},
				Routes: []Route{{From: []string{Any}, To: "gone"}}},
			"short": {Name: "short", Start: "write", Steps: map[string]Step{"write": {Command: "vet", Pass: "sung"}, "sung": ends(""), "binned": ends("")},
				Routes: []Route{{From: []string{Any}, To: "binned"}, {From: []string{"sung"}, To: "write"}}},
		},
		Queues: map[string]Queue{"train": {Workflow: "train", Start: "auto", Min: 1, Max: 5, AtOnce: 1}},
		Rules:  Rules{Default: "short"},
		Trial:  &Trials{Ends: []string{"write"}},
	})
}

func (w *world) raises(id, workflow, repository string) {
	w.t.Helper()
	w.must(w.book.Create(id, Created{Title: id, Workflow: workflow, Repository: repository}, owner))
}

func (w *world) worked(id string, r Revision) {
	w.t.Helper()
	w.must(w.book.Revise(id, Revision{ID: r.Base, Base: r.Base}, satelle))
	a := w.dues(id, KindCommand)
	done := a.Answer(Passed, "")
	done.After = &r
	w.must(w.book.Finish(done, satelle))
	w.dues(id, KindMove)
}

func (w *world) dues(id string, kind Kind) Action {
	w.t.Helper()
	due, err := w.book.Due()
	w.must(err)
	i := slices.IndexFunc(due, func(a Action) bool { return a.Kind == kind && (a.Item == id || kind == KindTask) })
	if i < 0 {
		w.t.Fatalf("no %s of %s is due: %+v", kind, id, due)
	}
	due[i].Item = id
	w.must(w.book.Do(due[i], satelle, "host-1"))
	return due[i]
}

func (w *world) landed(repository string) (landed, underway string) {
	w.t.Helper()
	_, state := w.fold()
	l := state.Landings(repository)
	of := func(list []Brings) string {
		var all []string
		for _, b := range list {
			all = append(all, b.Item+":"+b.Last().ID)
		}
		return strings.Join(all, " ")
	}
	return of(l.Landed), of(l.Underway)
}

func TestWhatAnItemLandedIsKnownFromHowItEnded(t *testing.T) {
	t.Parallel()
	w := newBranched(t)
	stands := func(when, landed, underway string) {
		t.Helper()
		if l, u := w.landed("child"); l != landed || u != underway {
			t.Errorf("%s these landed: %q, and these are under way: %q\nand not %q and %q", when, l, u, landed, underway)
		}
	}
	rev := func(id, base string) Revision { return Revision{ID: id, Base: base, Change: "change " + id} }
	applied, _ := w.fold()
	tried := *applied.set(applied.Current)
	tried.Source = "tried"
	w.must(w.book.Try("sto_tried", Created{Repository: "child"}, &tried, orchestrator))
	w.must(w.book.Revise("sto_tried", rev("t1", "b0"), satelle))
	if _, state := w.fold(); !state.Landings("child").Since.IsZero() {
		t.Error("the comparison starts at a trial")
	}

	w.pass(time.Hour)
	began := w.now()
	w.raises("sto_1", "song", "child")
	w.pass(time.Hour)
	w.worked("sto_1", rev("a1", "b1"))
	stands("while it waits to land,", "", "sto_1:a1")
	w.dues("tsk_1", KindTask)
	w.worked("tsk_1", rev("m1", "b1"))
	w.dues("sto_1", KindMove)
	stands("after a story and its release passed,", "tsk_1:m1 sto_1:a1", "")

	w.raises("sto_2", "short", "child")
	w.must(w.book.Revise("sto_2", rev("c1", "b2"), satelle))
	stands("while a story is open,", "tsk_1:m1 sto_1:a1", "sto_2:c1")
	w.must(w.book.Move("sto_2", "binned", "", "not wanted", owner))
	stands("after it was cancelled,", "tsk_1:m1 sto_1:a1", "")

	w.raises("sto_3", "short", "child")
	w.must(w.book.Revise("sto_3", rev("d1", "b2"), satelle))
	w.must(w.book.Reword("sto_3", Created{Title: "sto_3", Repository: "site"}, owner))
	w.worked("sto_3", rev("e1", "s1"))
	stands("after another was given a different repository,", "tsk_1:m1 sto_1:a1", "")
	if landed, _ := w.landed("site"); landed != "sto_3:e1" {
		t.Errorf("there it landed %q", landed)
	}

	w.raises("sto_4", "short", "child")
	w.worked("sto_4", rev("f1", "b3"))
	w.must(w.book.Move("sto_4", "write", "", "it lacks a verse", owner))
	stands("when a story that landed is opened again,", "tsk_1:m1 sto_1:a1 sto_4:f1", "sto_4:f1")
	w.worked("sto_4", rev("f2", "f1"))
	stands("after it landed again,", "tsk_1:m1 sto_1:a1 sto_4:f1 sto_4:f2", "")

	_, state := w.fold()
	l := state.Landings("child")
	if !l.Since.Equal(began) || l.Base != "b1" {
		t.Errorf("it starts at %s from %s, and not at %s from b1", l.Since, l.Base, began)
	}
	last := l.Landed[len(l.Landed)-1].Revisions
	if want := []Revision{{ID: "b3", Base: "b3"}, rev("f1", "b3"), rev("f2", "f1")}; !slices.EqualFunc(last, want, Revision.equal) {
		t.Errorf("its revisions are %+v, and not %+v", last, want)
	}
	if none := state.Landings("other"); !none.Since.IsZero() || len(none.Landed) != 0 {
		t.Errorf("a repository without a story has %+v", none)
	}
}

func TestACommitPastTheWorkflowIsRecordedOnceAndKeepsWhatWasSaidOfIt(t *testing.T) {
	t.Parallel()
	w := newBranched(t)
	w.raises("sto_1", "short", "child")
	made := w.now()
	w.pass(time.Hour)
	past := func(commit string) Past {
		return Past{Repository: "child", Branch: "main", Commit: commit, Author: "Mal", At: made, Subject: "Mend " + commit}
	}
	w.must(w.book.Strayed([]Past{past("one"), past("two")}, satelle))
	other := w.another("host-2").Book
	w.must(other.Strayed([]Past{past("two"), past("three")}, satelle))
	w.must(w.book.Strayed([]Past{past("three"), past("one")}, satelle))
	elsewhere := past("one")
	elsewhere.Repository = "site"
	w.must(w.book.Strayed([]Past{elsewhere}, satelle))
	strays := func() []Stray { _, state := w.fold(); return state.Strays() }
	var got []string
	for _, s := range strays() {
		got = append(got, s.Repository+" "+s.Commit)
	}
	if want := []string{"child one", "child two", "child three", "site one"}; !slices.Equal(got, want) {
		t.Fatalf("recorded are %v and not %v", got, want)
	}
	if first := strays()[0]; first.Past != past("one") || !first.Reached.Equal(made.Add(time.Hour)) {
		t.Errorf("it is recorded as %+v", first)
	}

	one, two, three := strays()[0].Event, strays()[1].Event, strays()[2].Event
	n := len(w.store.events)
	w.refused(w.book.SawPast(1, owner), "event 1 is nothing that waits to be seen")
	w.refused(w.book.SawPast(one, satelle), "only a person says that they saw it")
	w.refused(w.book.SawPast(one, orchestrator), "only a person says that they saw it")
	w.refused(w.book.Explain(one, "sto_1", " ", owner), "it needs a reason")
	w.refused(w.book.Explain(1, "sto_1", "mine", owner), "event 1 is no commit that reached a branch without a story")
	w.refused(w.book.Explain(one, "sto_9", "mine", owner), "there is no story sto_9")
	w.refused(w.book.Explain(one, "", "mine", orchestrator), "only a person says what such a commit was")
	if len(w.store.events) != n {
		t.Fatal("what is refused was recorded")
	}
	w.must(w.book.SawPast(three, owner))
	w.refused(w.book.SawPast(three, owner), "is nothing that waits to be seen")
	w.must(w.book.Explain(two, "sto_1", "it was pushed too early", owner))
	if s := strays(); s[1].Explained != "belongs to sto_1: it was pushed too early" || s[2].Explained != "" {
		t.Errorf("explained are %+v", s)
	}
	w.must(w.book.Explain(two, "", "the hotfix of the night", owner))
	if s := strays(); s[0].Said || !s[1].Said || !s[2].Said || s[3].Said {
		t.Errorf("these are still to be seen or not: %+v", s)
	} else if s[1].Explained != "was meant: the hotfix of the night" {
		t.Errorf("the last word is not the one that is kept: %+v", s[1])
	}
	var kept []string
	for _, e := range w.store.events[n:] {
		w.must(with(e, func(v pastRuling) { kept = append(kept, strings.TrimSpace(e.Operation+" "+e.Subject)+": "+v.Reason) }))
	}
	if want := []string{"branch.seen: commit three of child was seen", "branch.explained sto_1: commit two of child belongs to sto_1: it was pushed too early",
		"branch.explained: commit two of child was meant: the hotfix of the night"}; !slices.Equal(kept, want) {
		t.Errorf("the ledger holds\n%s\nand not\n%s", strings.Join(kept, "\n"), strings.Join(want, "\n"))
	}
}
