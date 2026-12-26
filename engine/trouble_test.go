package engine

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func quillLacks(kind string, items ...string) Trouble {
	return Trouble{Key: "lacks-quill", Kind: kind, For: ForOrchestrator, Title: "quill: missing", Follows: "No machine has it", Reason: "it is not installed", Machines: []string{"nuc (host 1)"}, Items: items}
}

func (w *world) finds(found ...Trouble) []Trouble {
	w.t.Helper()
	w.must(w.book.Troubled(found, func(Trouble) bool { return false }, satelle))
	_, state := w.fold()
	return state.Troubles
}

func (w *world) troubles() (said []string) {
	w.t.Helper()
	events, _ := w.store.Read(0)
	for _, e := range events {
		if strings.HasPrefix(e.Operation, "trouble.") {
			var v troubleEvent
			w.must(json.Unmarshal([]byte(e.Evidence), &v))
			said = append(said, fmt.Sprintf("%s %s %s<%s", strings.TrimPrefix(e.Operation, "trouble."), e.Subject, v.Kind, v.Was))
		}
	}
	return said
}

func TestATroubleThatGetsWorseOrBetterStaysTheSameAction(t *testing.T) {
	t.Parallel()
	w := newBranched(t)
	first := w.finds(quillLacks(KindLimit))
	began := w.now()
	if len(first) != 1 || first[0].ID != w.book.f.head.Sequence || !first[0].Since.Equal(began) || first[0].By != satelle.Name {
		t.Fatalf("it is recorded as %+v", first)
	}
	id := first[0].ID
	for _, found := range []Trouble{quillLacks(KindBlocker, "sto_1"), quillLacks(KindBlocker, "sto_1", "sto_2"), quillLacks(KindLimit)} {
		w.pass(time.Hour)
		if now := w.finds(found); len(now) != 1 || now[0].ID != id || now[0].Kind != found.Kind || !slices.Equal(now[0].Items, found.Items) || !now[0].Since.Equal(began) {
			t.Errorf("after %+v it is %+v", found, now)
		}
		again := found
		again.Follows, again.Reason, again.Until = "It is said in other words", "the load is 7.31", time.Time{}
		w.finds(again)
	}
	want := []string{"raised %d limit<", "changed %d blocker<limit", "changed %d blocker<blocker", "changed %d limit<blocker"}
	for i := range want {
		want[i] = fmt.Sprintf(want[i], id)
	}
	if got := w.troubles(); !slices.Equal(got, want) {
		t.Errorf("the ledger has %q, and not %q", got, want)
	}
}

func TestATroubleThatComesBackIsANewAction(t *testing.T) {
	t.Parallel()
	w := newBranched(t)
	other := Trouble{Key: "away-2", Kind: KindLimit, For: ForOrchestrator, Title: "nuc: no answer"}
	both := w.finds(quillLacks(KindLimit), other)
	if len(both) != 2 || both[1].ID != both[0].ID+1 {
		t.Fatalf("two at once are %+v", both)
	}
	w.must(w.book.Troubled([]Trouble{other}, func(t Trouble) bool { return t.Key == "lacks-quill" }, satelle))
	if now := w.finds(quillLacks(KindLimit), other); !slices.EqualFunc(now, both, func(a, b Trouble) bool { return a.ID == b.ID }) {
		t.Errorf("one that is not known to be over ended: %+v", now)
	}
	if left := w.finds(other); len(left) != 1 || left[0].ID != both[1].ID {
		t.Errorf("once its cause is gone the open ones are %+v", left)
	}
	w.pass(time.Hour)
	if now := w.finds(quillLacks(KindLimit), other); len(now) != 2 || now[1].ID <= both[1].ID || !now[1].Since.Equal(w.now()) {
		t.Errorf("when it is there again the open ones are %+v", now)
	}
}

func TestAnAnswerToABlockerIsRefusedWithWhatEndsIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "plan")))
	id := w.finds(quillLacks(KindBlocker, "sto_1"))[0].ID
	want := fmt.Sprintf("action %d is a blocker that satelle raised: it takes no answer, and ends by itself when its cause is gone", id)
	w.refused(w.book.Reply(id, "done", "it is there", owner), want)
	w.refused(w.book.Withdraw(id, "it is there", orchestrator), want)
	w.finds()
	w.refused(w.book.Reply(id, "done", "it is there", owner), "there is no open action")
	w.create("sto_1", Created{})
	about := w.raisesAs(orchestrator, limitOn("sto_1"), 0)
	w.refused(w.book.Reply(about, "done", "it is there", owner), fmt.Sprintf("action %d is a limit that %s raised: it takes no answer, and ends by itself when no story that it is about is open: sto_1", about, orchestrator.Name))
	factory := w.raisesAs(orchestrator, limitOn(""), 0)
	if err := w.book.Reply(factory, "done", "it is there", owner); err == nil || !strings.HasSuffix(err.Error(), "raised: it takes no answer") {
		t.Errorf("an answer to one about the factory gets %v", err)
	}
}
