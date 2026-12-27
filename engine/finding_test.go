package engine

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/orbelle/satelle/v2/ledger"
)

var reader = Actor{Name: "reviewer", Kind: ledger.KindAgent}

func reading(t *testing.T) *Set {
	t.Helper()
	return manned(startingAt(t, "plan", "factory.toml", `review = "plan-review"`, "review = \"plan-review\"\nsatelle = true"))
}

func (w *world) reviewedIn(id, session string) Action {
	w.t.Helper()
	work := w.first(KindAgent, id)
	w.must(w.book.begin(work, satelle, "host 1", Author{Session: "work of " + session, Family: "one"}))
	w.passed(work)
	review := w.first(KindCold, id)
	w.must(w.book.begin(review, satelle, "host 1", Author{Session: session, Family: "two"}))
	return review
}

func (w *world) judged(review Action, session string) {
	w.t.Helper()
	w.must(w.book.Finish(review.result(Report{Verdict: Passed, Session: session}), satelle))
}

func TestAnEntryNamesTheReviewThatWroteItAndChangesNothingElse(t *testing.T) {
	t.Parallel()
	w := newWorld(t, reading(t))
	w.create("sto_1", Created{Revision: Revision{ID: "r1"}})
	review := w.reviewedIn("sto_1", "one")
	_, was := w.fold()
	due, err := w.book.Due()
	w.must(err)
	w.must(w.book.Found("sto_1", Finding{Kind: FindingUnchecked, Text: " no disk to try it on\n", Agent: "clerk", Gate: "plan-review", Session: "one", Revision: "r9"}, reader))
	events, _ := w.store.Read(0)
	last := events[len(events)-1]
	var got Finding
	w.must(json.Unmarshal([]byte(last.Evidence), &got))
	want := Finding{FindingUnchecked, "no disk to try it on", "reviewer", "plan-review", "one", "r1"}
	if got != want || last.Operation != OpFinding || last.Subject != "sto_1" || last.Station != "plan" || last.Actor != "reviewer" {
		t.Errorf("the ledger holds %+v", last)
	}
	_, is := w.fold()
	now, err := w.book.Due()
	w.must(err)
	if !reflect.DeepEqual(is.Items, was.Items) || !reflect.DeepEqual(is.Troubles, was.Troubles) || !reflect.DeepEqual(now, due) {
		t.Errorf("after the entry the item is %+v and due is %+v", is.Items["sto_1"], now)
	}
	w.judged(review, "one")
	w.first(KindMove, "sto_1")
}

func TestOnlyTheSessionOfARunningReviewWritesWhatItFound(t *testing.T) {
	t.Parallel()
	w := newWorld(t, reading(t))
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.create(id, Created{Revision: Revision{ID: "r1"}})
	}
	review := w.reviewedIn("sto_1", "one")
	w.reviewedIn("sto_2", "two")
	work := w.first(KindAgent, "sto_3")
	w.must(w.book.begin(work, satelle, "host 1", Author{Session: "three", Family: "one"}))
	right := Finding{Kind: FindingFound, Text: "a gap", Gate: "plan-review", Session: "one"}
	refused := func(what, item, want string, by Actor, change func(*Finding)) {
		t.Helper()
		f := right
		change(&f)
		events, _ := w.store.Read(0)
		err := w.book.Found(item, f, by)
		w.refused(err, want)
		if now, _ := w.store.Read(0); len(now) != len(events) {
			t.Errorf("%s is refused and written", what)
		}
	}
	same := func(*Finding) {}
	const none = "does not judge "
	refused("another session", "sto_1", none, reader, func(f *Finding) { f.Session = "two" })
	refused("no session", "sto_1", none, reader, func(f *Finding) { f.Session = "" })
	refused("another item", "sto_2", none, reader, same)
	refused("no item", "sto_9", "there is no item", reader, same)
	refused("another gate", "sto_1", none, reader, func(f *Finding) { f.Gate = "review" })
	refused("another agent", "sto_1", none, Actor{Name: "coder", Kind: ledger.KindAgent}, same)
	refused("the work of a step", "sto_3", none, Actor{Name: work.Agent, Kind: ledger.KindAgent}, func(f *Finding) { f.Session, f.Gate = "three", "" })
	refused("another kind", "sto_1", `"wish" is neither`, reader, func(f *Finding) { f.Kind = "wish" })
	refused("a blank text", "sto_1", "says nothing", reader, func(f *Finding) { f.Text = " \n" })
	refused("a zero byte", "sto_1", "without a zero byte", reader, func(f *Finding) { f.Text = "a\x00b" })
	w.must(w.book.Found("sto_1", right, reader))
	w.judged(review, "one")
	refused("a review that has ended", "sto_1", none, reader, same)
	w.must(w.book.Found("sto_2", Finding{Kind: FindingFound, Text: "a gap", Gate: "plan-review", Session: "two"}, reader))
	w.must(w.book.Revise("sto_2", Revision{ID: "r2"}, satelle))
	refused("a review of an earlier revision", "sto_2", none, reader, func(f *Finding) { f.Session = "two" })

	w = newWorld(t, manned(startingAt(t, "plan")))
	w.create("sto_1", Created{Revision: Revision{ID: "r1"}})
	w.reviewedIn("sto_1", "one")
	refused("a gate without the key", "sto_1", none, reader, same)
}
