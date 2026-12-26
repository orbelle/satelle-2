package engine

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func picture(name string) ledger.Attachment {
	return ledger.Attachment{Name: name, Type: "image/png", Size: 3, SHA256: strings.Repeat("0a", 32)}
}

func (w *world) forWork(id string) (names []string) {
	w.t.Helper()
	it := w.item(id)
	for _, a := range it.ForWork() {
		names = append(names, a.Name)
	}
	return names
}

func (w *world) newest() ledger.Event {
	w.t.Helper()
	events, err := w.store.Read(0)
	w.must(err)
	return events[len(events)-1]
}

func TestAnAnswerAMessageAndARequestKeepTheAttachmentsThatTheyName(t *testing.T) {
	t.Parallel()
	both := []ledger.Attachment{picture("the door.png"), picture("the gate.png")}
	atAction := func(call *Call, answer string) func(t *testing.T) (*world, string, error) {
		return func(t *testing.T) (*world, string, error) {
			w := newWorld(t, firstly(startingAt(t, "code")))
			w.create("sto_1", Created{})
			w.must(w.book.Move("sto_1", "blocked", "", "wait", owner))
			w.asks("sto_1", call)
			return w, "sto_1", w.book.ReplyWith(w.called("sto_1").ID, answer, "look at it", both, owner)
		}
	}
	for name, c := range map[string]struct {
		does              func(t *testing.T) (*world, string, error)
		operation, with   string
		words, by, atStep string
	}{
		"an answer":            {atAction(toDo(), "done"), OpReplied, WithAnswer, "look at it", owner.Name, "blocked"},
		"an answer that moves": {atAction(moving(toDo(), "done", "code"), "done"), OpMoved, WithAnswer, "look at it", owner.Name, "code"},
		"an answer at a parked step": {func(t *testing.T) (*world, string, error) {
			w := harbour(t)
			n := w.anchors("sto_1")
			return w, "sto_1", w.book.ReplyWith(n, "1", "look at it", both, owner)
		}, OpMoved, WithAnswer, "look at it", owner.Name, "code"},
		"an answer that waits for a gate": {func(t *testing.T) (*world, string, error) {
			w := harbour(t)
			n := w.anchors("sto_1")
			return w, "sto_1", w.book.ReplyWith(n, "2", "look at it", both, owner)
		}, OpRequested, WithAnswer, "look at it", owner.Name, "blocked"},
		"an answer to a gate": {func(t *testing.T) (*world, string, error) {
			w := asksInWords(t, nil)
			return w, "sto_1", w.book.ReplyWith(w.puts("sto_1").ID, "yes", "look at it", both, owner)
		}, OpFinished, WithAnswer, "look at it", owner.Name, "read"},
		"a message": {func(t *testing.T) (*world, string, error) {
			w := newWorld(t, manned(startingAt(t, "code")))
			w.create("sto_1", Created{})
			_, err := w.book.TellWith("sto_1", "look at it", both, bystander)
			return w, "sto_1", err
		}, OpWishTold, WithMessage, "look at it", bystander.Name, "code"},
		"a request": {func(t *testing.T) (*world, string, error) {
			w := newWorld(t, requests(t, "factory.toml", "[depends]", "[requests]\nworkflow = \"chore\"\n\n[depends]"))
			_, _, err := w.book.Request("sto_1", Created{Title: "a door", Text: "look at it", Attachments: both}, owner)
			return w, "sto_1", err
		}, OpCreated, WithRequest, "look at it", owner.Name, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, id, err := c.does(t)
			w.must(err)
			e, it := w.newest(), w.item(id)
			if e.Operation != c.operation || c.atStep != "" && it.Step != c.atStep {
				t.Fatalf("it is recorded as %s, and the item is at %s", e.Operation, it.Step)
			}
			var want []Attached
			for _, a := range both {
				want = append(want, Attached{Attachment: a, Event: e.Sequence, By: c.by, At: w.now(), With: c.with, Words: c.words})
			}
			if !reflect.DeepEqual(it.Attached, want) || !reflect.DeepEqual(it.ForWork(), want) {
				t.Errorf("the item holds %+v\nand its work gets %+v\nand not %+v", it.Attached, it.ForWork(), want)
			}
			if got, found := it.Attachment(e.Sequence, "the gate.png"); !found || got != want[1] {
				t.Errorf("by its event and its name it is %+v", got)
			}
		})
	}
}

func TestWordsWithAnAttachmentThatCannotStandAreRefusedAsAWhole(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(requests(t, "factory.toml", "[depends]", "[requests]\nworkflow = \"chore\"\n\n[depends]")))
	w.create("sto_1", Created{})
	w.asks("sto_1", toDo())
	before := w.newest().Sequence
	for want, with := range map[string][]ledger.Attachment{
		"does not name an attachment": {picture("a/b")},
		"two attachments":             {picture("a.png"), picture("a.png")},
	} {
		w.refused(w.book.ReplyWith(w.called("sto_1").ID, "done", "", with, owner), want)
		_, err := w.book.TellWith("sto_1", "look", with, owner)
		w.refused(err, want)
		_, _, err = w.book.Request("sto_2", Created{Title: "a door", Attachments: with}, owner)
		w.refused(err, want)
	}
	if w.newest().Sequence != before || w.item("sto_1").Call == nil {
		t.Errorf("what was refused is in the ledger\n%s", w.history("sto_1"))
	}
}

func TestAResultWithAnAttachmentThatCannotStandIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, firstly(startingAt(t, "code")))
	w.create("sto_1", Created{})
	due, err := w.book.Due()
	w.must(err)
	i := slices.IndexFunc(due, func(a Action) bool { return a.Item == "sto_1" && a.Kind != KindWait })
	w.must(w.book.Do(due[i], satelle, "desk"))
	before := w.newest().Sequence
	r := due[i].Answer(Passed, "as shown")
	r.Attachments = []ledger.Attachment{picture("a/b")}
	w.refused(w.book.Finish(r, satelle), "does not name an attachment")
	if w.newest().Sequence != before {
		t.Errorf("what was refused is in the ledger\n%s", w.history("sto_1"))
	}
	r.Attachments = []ledger.Attachment{picture("a.png")}
	w.must(w.book.Finish(r, satelle))
	if it := w.item("sto_1"); len(it.Attached) != 1 || it.Attached[0].Name != "a.png" {
		t.Errorf("the story holds the attachments %+v", it.Attached)
	}
}

func TestAnAttachmentThatWasTakenAwayIsGivenToNoWork(t *testing.T) {
	t.Parallel()
	w := rostered(t, true)
	cy := w.person("cy")
	message, err := w.book.TellWith("held", "look", []ledger.Attachment{picture("a.png"), picture("b.png"), picture("c.png")}, cy)
	w.must(err)
	for _, by := range []Actor{{Name: "zoe", Kind: ledger.KindPerson}, {Name: "coder", Kind: ledger.KindAgent}, {Name: cy.Name, Kind: ledger.KindAgent}} {
		if err := w.book.Detach("held", message, "a.png", by); err == nil {
			t.Errorf("%s, %s, takes away what is not theirs", by.Name, by.Kind)
		}
	}
	w.refused(w.book.Detach("held", message, "d.png", cy), "this needs the right change")
	w.pass(time.Minute)
	w.must(w.book.Detach("held", message, "a.png", cy))
	e, at := w.newest(), w.now()
	if e.Operation != OpAttachmentRemoved || e.Subject != "held" || e.Actor != cy.Name {
		t.Errorf("the event is %+v", e)
	}
	w.pass(time.Minute)
	w.must(w.book.Detach("held", message, "b.png", w.person("ann")))
	if got := w.forWork("held"); !slices.Equal(got, []string{"c.png"}) {
		t.Errorf("work gets %q", got)
	}
	it := w.item("held")
	if a, found := it.Attachment(message, "a.png"); !found || a.Away == nil || *a.Away != (Removed{cy.Name, at}) || a.Attachment != picture("a.png") {
		t.Errorf("what was taken away stands as %+v", a)
	}
	w.refused(w.book.Detach("held", message, "a.png", w.person("ann")), "was taken away by cy")
	w.refused(w.book.Detach("held", message, "d.png", w.person("ann")), `no attachment "d.png" came to held`)
	w.refused(w.book.Detach("none", message, "c.png", w.person("ann")), "there is no item none")
}

func TestTheAttachmentsOfAnAnswerThatWasTakenBackAreGivenToNoWork(t *testing.T) {
	t.Parallel()
	w, id := atCode(t)
	w.asks(id, toDecide())
	w.must(w.book.ReplyWith(w.called(id).ID, "1", "so", []ledger.Attachment{picture("wrong.png")}, owner))
	w.back(w.newest().Sequence)
	if got := w.forWork(id); len(got) != 0 {
		t.Errorf("after the answer was taken back work gets %q", got)
	}
	w.must(w.book.ReplyWith(w.called(id).ID, "2", "so", []ledger.Attachment{picture("right.png")}, owner))
	if got := w.forWork(id); !slices.Equal(got, []string{"right.png"}) {
		t.Errorf("after the second answer work gets %q", got)
	}
}
