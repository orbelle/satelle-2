package engine

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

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

func (w *world) entry(id, kind, text string) uint64 {
	w.t.Helper()
	w.must(w.book.Note(OpFinding, id, Finding{Kind: kind, Text: text, Agent: reader.Name, Gate: "plan-review"}, reader))
	number, _ := w.book.Head()
	return number
}

func TestAnEntryNamesTheReviewThatWroteItAndChangesNothingElse(t *testing.T) {
	t.Parallel()
	w := newWorld(t, reading(t))
	w.create("sto_1", Created{Revision: Revision{ID: "r1"}})
	review := w.reviewedIn("sto_1", "one")
	_, was := w.fold()
	due, err := w.book.Due()
	w.must(err)
	w.must(w.book.Found("sto_1", Finding{Kind: FindingUnchecked, Text: " no disk to try it on\n", Agent: "clerk", Gate: "review", Session: "one", Revision: "r9"}, reader))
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
	it := is.Items["sto_1"]
	if len(it.Entries) != 1 || it.Entries[0].ID != last.Sequence || it.Entries[0].Finding != want || it.Entries[0].State != EntryOpen {
		t.Errorf("the item holds the entries %+v", it.Entries)
	}
	it.Entries = nil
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
	right := Finding{Kind: FindingFound, Text: "a gap", Session: "one"}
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
	refused("another agent", "sto_1", none, Actor{Name: "coder", Kind: ledger.KindAgent}, same)
	refused("the work of a step", "sto_3", none, Actor{Name: work.Agent, Kind: ledger.KindAgent}, func(f *Finding) { f.Session = "three" })
	refused("another kind", "sto_1", `"wish" is neither`, reader, func(f *Finding) { f.Kind = "wish" })
	refused("a blank text", "sto_1", "says nothing", reader, func(f *Finding) { f.Text = " \n" })
	refused("a zero byte", "sto_1", "without a zero byte", reader, func(f *Finding) { f.Text = "a\x00b" })
	w.must(w.book.Found("sto_1", right, reader))
	w.judged(review, "one")
	refused("a review that has ended", "sto_1", none, reader, same)
	w.must(w.book.Found("sto_2", Finding{Kind: FindingFound, Text: "a gap", Session: "two"}, reader))
	w.must(w.book.Revise("sto_2", Revision{ID: "r2"}, satelle))
	refused("a review of an earlier revision", "sto_2", none, reader, func(f *Finding) { f.Session = "two" })

	w = newWorld(t, manned(startingAt(t, "plan")))
	w.create("sto_1", Created{Revision: Revision{ID: "r1"}})
	w.reviewedIn("sto_1", "one")
	refused("a gate without the key", "sto_1", none, reader, same)
}

func TestAnAnswerToAnEntryLeavesTheVerdictAndTheStepAsTheyAre(t *testing.T) {
	t.Parallel()
	w := newWorld(t, reading(t))
	w.create("sto_1", Created{Revision: Revision{ID: "r1"}})
	review := w.reviewedIn("sto_1", "one")
	w.must(w.book.Found("sto_1", Finding{Kind: FindingUnchecked, Text: "no disk to try it on", Session: "one"}, reader))
	number, _ := w.book.Head()
	w.judged(review, "one")
	_, was := w.fold()
	due, err := w.book.Due()
	w.must(err)
	w.pass(time.Minute)
	w.must(w.book.Settle(number, " it holds on a disk\n", orchestrator))
	_, is := w.fold()
	now, err := w.book.Due()
	w.must(err)
	it, before := is.Items["sto_1"], was.Items["sto_1"]
	want := before.Entries[0]
	want.State, want.By, want.Answered, want.Answer = EntryAnswered, orchestrator.Name, w.now(), "it holds on a disk"
	if len(it.Entries) != 1 || !reflect.DeepEqual(it.Entries[0], want) {
		t.Errorf("the entry is %+v, and not %+v", it.Entries, want)
	}
	it.Entries, before.Entries = nil, nil
	if !reflect.DeepEqual(is.Items, was.Items) || !reflect.DeepEqual(is.Troubles, was.Troubles) || !reflect.DeepEqual(now, due) {
		t.Errorf("after the answer the item is %+v and due is %+v", it, now)
	}
	w.first(KindMove, "sto_1")
}

func TestOnlyAnOpenEntryOfWhatWasNotCheckedTakesAnAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t, reading(t))
	w.create("sto_1", Created{Revision: Revision{ID: "r1"}})
	found, open, answered := w.entry("sto_1", FindingFound, "a gap"), w.entry("sto_1", FindingUnchecked, "no disk"), w.entry("sto_1", FindingUnchecked, "no page")
	w.must(w.book.Settle(answered, "the page opens", orchestrator))
	events, _ := w.store.Read(0)
	for _, c := range []struct {
		number     uint64
		text, want string
	}{
		{found, "it is mended", fmt.Sprintf("entry %d says what was found", found)},
		{answered, "it does not", fmt.Sprintf("entry %d was answered by %s", answered, orchestrator.Name)},
		{1, "it holds", "there is no entry 1 of what was found"},
		{open, " \n", "says nothing"},
		{open, "a\x00b", "without a zero byte"},
	} {
		w.refused(w.book.Settle(c.number, c.text, orchestrator), c.want)
	}
	if now, _ := w.store.Read(0); len(now) != len(events) {
		t.Errorf("what was refused wrote %+v", now[len(events):])
	}
}
