package engine

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func (w *world) leaves(id, text string, by Actor) uint64 {
	w.t.Helper()
	n, err := w.book.Tell(id, text, by)
	w.must(err)
	return n
}

func forWish(by Actor, message uint64) Actor {
	by.Wish = message
	return by
}

func (w *world) causeOf(op string) (message uint64) {
	w.t.Helper()
	for _, e := range slices.Backward(w.store.events) {
		if e.Operation == op {
			var said struct{ ForMessage uint64 }
			w.must(json.Unmarshal([]byte(e.Evidence), &said))
			return said.ForMessage
		}
	}
	w.t.Fatalf("the ledger holds no %s", op)
	return 0
}

func TestWhoeverMayAskLeavesAMessageOnAnyItemOpenOrEnded(t *testing.T) {
	t.Parallel()
	w := rostered(t, true)
	_, _, err := w.book.Request("wished", Created{Title: "A lamp"}, w.person("cy"))
	w.must(err)
	a := w.due(KindOffer, "")[0]
	a.Item = "tsk_1"
	w.must(w.book.Start(a, w.person("ann")))
	w.must(w.book.Move("plain", "burnt", "", "", w.person("both")))
	asked := w.leaves("wished", "Is it seen?", w.person("cy"))
	if it := w.item("wished"); it.Ended || len(it.Wishes) != 1 || it.Wishes[0].ID != asked {
		t.Errorf("the open request holds %+v", it.Wishes)
	}
	_, _, err = w.book.Request("over", Created{Title: "A mat"}, w.person("cy"))
	w.must(err)
	w.must(w.book.Move("over", "burnt", "", "", w.person("both")))
	if task := w.item("tsk_1"); !task.IsTask() || !w.item("plain").Ended || !w.item("over").Ended {
		t.Fatal("there is no task, ended story and ended request to write about")
	}
	for _, id := range []string{"held", "tsk_1", "plain", "over"} {
		at := w.now()
		n := w.leaves(id, "Move it\nto the front", w.person("cy"))
		want := []Wish{{ID: n, From: "cy", Role: "user", At: at, Text: "Move it\nto the front", State: WishOpen}}
		if got := w.item(id).Wishes; !slices.Equal(got, want) {
			t.Errorf("%s holds %+v, and not %+v", id, got, want)
		}
		w.pass(time.Minute)
	}
	work := w.due(KindCommand, "tsk_1")[0]
	w.must(w.book.Do(work, satelle, "host-1"))
	w.must(w.book.Finish(work.Answer(Passed, "fine"), satelle))
	w.does(KindMove, "tsk_1")
	n := w.leaves("tsk_1", "Again", w.person("cy"))
	if task := w.item("tsk_1"); !task.Ended || len(task.Wishes) != 2 || task.Wishes[1].ID != n {
		t.Errorf("the ended task holds %+v", task.Wishes)
	}
	_, err = w.book.Tell("held", " \n", w.person("cy"))
	w.refused(err, "a text")
	_, err = w.book.Tell("none", "a word", w.person("cy"))
	w.refused(err, "there is no item none")
}

func TestAMessageToTheOrchestratorChangesNothingOfTheItem(t *testing.T) {
	t.Parallel()
	w := rostered(t, true)
	w.must(w.book.Move("told", "burnt", "", "", w.person("both")))
	w.must(w.book.Order([]string{"plain"}, w.person("ann")))
	task := w.due(KindOffer, "")[0]
	task.Item = "tsk_1"
	w.must(w.book.Start(task, w.person("ann")))
	work := w.due(KindCommand, "tsk_1")[0]
	w.must(w.book.Do(work, satelle, "host-1"))
	allDue := func() []Action {
		t.Helper()
		all, err := w.book.Due()
		w.must(err)
		return all
	}
	for _, id := range []string{"tsk_1", "bagged", "held", "asked", "signed", "plain", "told"} {
		was, due := w.item(id), allDue()
		_, before := w.fold()
		w.leaves(id, "Stop it at once", w.person("cy"))
		now := w.item(id)
		_, after := w.fold()
		if len(now.Wishes) != 1 {
			t.Errorf("%s has %d messages", id, len(now.Wishes))
		}
		now.Wishes = nil
		if !reflect.DeepEqual(now, was) {
			t.Errorf("a message made of %s\n%+v\nwhich was\n%+v", id, now, was)
		}
		if !slices.Equal(after.Line, before.Line) || !reflect.DeepEqual(allDue(), due) {
			t.Errorf("after a message about %s the order is %v and this is due: %+v", id, after.Line, allDue())
		}
	}
	w.must(w.book.Finish(work.Answer(Passed, "swept"), satelle))
	if it := w.item("tsk_1"); it.Work == nil || it.Work.Verdict != Passed {
		t.Errorf("the work that was under way does not count: %+v", it.Work)
	}
}

func TestAMoveThatGatesJudgeNamesItsMessageWhenItIsMade(t *testing.T) {
	t.Parallel()
	set := smallFlow(t, "one", `start = "first"
[steps.first]
[[route]]
from = ["first"]
to = "done"
gates = [["small"]]
[gates.small]
command = "small"
`)
	w := newWorld(t, set)
	w.create("sto_1", Created{Title: "one"})
	w.must(w.book.Revise("sto_1", Revision{ID: "made"}, satelle))
	wish := w.leaves("sto_1", "Close it", writer)
	w.must(w.book.Move("sto_1", "done", "", "as asked", forWish(orchestrator, wish)))
	if got := w.causeOf(OpRequested); got != wish {
		t.Errorf("the request names message %d, and not %d", got, wish)
	}
	gate := w.due(KindCommand, "sto_1")[0]
	w.must(w.book.Do(gate, satelle, "host-1"))
	w.must(w.book.Finish(gate.Answer(Passed, "fine"), satelle))
	w.must(w.book.Do(w.due(KindMove, "sto_1")[0], satelle, ""))
	if got := w.causeOf(OpMoved); got != wish || w.item("sto_1").Step != "done" {
		t.Errorf("the move names message %d, and not %d; the story is at %s", got, wish, w.item("sto_1").Step)
	}
}

func TestADeclinedMessageSaysWhyAndWhatElseWouldBeAffected(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	wish := w.leaves("sto_1", "Cancel it", writer)
	w.refused(w.book.DeclineWish(wish, "", "it is needed", orchestrator), "names what else would be affected")
	w.refused(w.book.DeclineWish(wish, "sto_2\nsto_3", "it is needed", orchestrator), "one line")
	w.refused(w.book.DeclineWish(wish, "sto_2", " ", orchestrator), "a text")
	w.must(w.book.DeclineWish(wish, "sto_2 waits for it", "it is needed", orchestrator))
	got := w.item("sto_1").Wishes[0]
	if got.State != WishDeclined || got.Answer != "it is needed" || got.Affects != "sto_2 waits for it" || got.By != "conductor" || got.Answered.IsZero() {
		t.Errorf("the declined message is %+v", got)
	}
	w.refused(w.book.Pause("sto_1", "", time.Time{}, "why", forWish(orchestrator, wish)), "was declined by conductor")
	if w.item("sto_1").Paused != nil {
		t.Error("a hold for a declined message was made")
	}
}

func TestAnAnsweredMessageIsFollowedByAnotherInOrder(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	first := w.leaves("sto_1", "Hold it", writer)
	other := w.leaves("sto_2", "And this one", writer)
	w.must(w.book.AnswerWish(first, "It is held", orchestrator))
	w.refused(w.book.AnswerWish(first, "Again", orchestrator), "was answered by conductor, and a new message can follow it")
	w.refused(w.book.DeclineWish(first, "sto_2", "no", orchestrator), "was answered by conductor")
	second := w.leaves("sto_1", "Until when?", writer)
	w.must(w.book.Restart())
	it := w.item("sto_1")
	if len(it.Wishes) != 2 || it.Wishes[0].ID != first || it.Wishes[0].Answer != "It is held" || it.Wishes[1].ID != second || it.Wishes[1].State != WishOpen {
		t.Errorf("the messages are %+v", it.Wishes)
	}
	_, state := w.fold()
	var open []uint64
	for _, u := range UnansweredWishes(state) {
		open = append(open, u.ID)
	}
	if !slices.Equal(open, []uint64{other, second}) {
		t.Errorf("nobody answered %v, and not %d and %d", open, other, second)
	}
}

func TestAMessageGivesNobodyARightThatTheyLack(t *testing.T) {
	t.Parallel()
	w := rostered(t, true)
	wish := w.leaves("plain", "Do all of it", w.person("ann"))
	own := w.leaves("plain", "Hold it", w.person("cy"))
	conductor := forWish(orchestrator, wish)
	w.must(w.book.Release(w.called("doubted").ID, "the account", conductor))
	w.refused(w.book.Reply(w.called("doubted").ID, ReplyDone, "", conductor), "this needs the right answer")
	w.refused(w.book.Move("plain", "burnt", "", "", conductor), "is for owner, and conductor is not one")
	_, err := w.book.Apply(staffed("three"), conductor)
	w.refused(err, "this needs the right manage")
	w.refused(w.book.Pause("plain", "", time.Time{}, "why", forWish(w.person("cy"), own)), "this needs the right change")
	w.refused(w.book.Create("new", Created{}, forWish(w.person("cy"), own)), "this needs the right change")
	w.refused(w.book.AnswerWish(own, "I do", w.person("cy")), "this needs the right change")
	client := Client("Claude for ann", "ann")
	w.refused(w.book.AnswerWish(wish, "I do", client), "a person of the factory or the orchestrator, and Claude for ann is neither")
	w.refused(w.book.DeclineWish(wish, "all", "no", Actor{Name: "agent", Kind: ledger.KindAgent, For: "ann"}), "is neither")
	w.refused(w.book.Move("plain", "yard", "", "", forWish(client, wish)), "is neither")
	w.refused(w.book.Move("plain", "yard", "", "", forWish(orchestrator, 1)), "there is no message 1 to the orchestrator")
	if it := w.item("plain"); it.Step != "inbox" || it.Paused != nil || len(UnansweredWishes(State{Items: map[string]*Item{"plain": &it}, Order: []string{"plain"}})) != 2 {
		t.Errorf("what was refused changed the story: %+v", it)
	}
}

func TestANoteOfTheOrchestratorWaitsForNobodyAndOtherMessagesDo(t *testing.T) {
	t.Parallel()
	for name, described := range map[string]bool{"with roles": true, "without roles": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := rostered(t, described)
			w.must(w.book.Move("told", "burnt", "", "", w.person("both")))
			if !w.item("told").Ended || w.item("plain").Ended {
				t.Fatal("there is no ended and no open story to write about")
			}
			_, before := w.fold()
			waits := len(UnansweredWishes(before))
			notes := map[uint64]string{}
			for _, id := range []string{"plain", "told"} {
				notes[w.leaves(id, "Mind the margin", orchestrator)] = id
			}
			if described {
				w.must(w.book.Act(RightAsk, OpWishTold, "plain", wordsOfWish{Text: "From before"}, orchestrator))
				_, now := w.fold()
				old := now.Items["plain"].Wishes
				notes[old[len(old)-1].ID] = "plain"
			}
			asked := []uint64{w.leaves("plain", "Hold it", writer), w.leaves("told", "Bring it back", Client("Claude for ann", "ann"))}
			w.must(w.book.Restart())
			for n, id := range notes {
				it := w.item(id)
				if got := it.wish(n); got.State != WishNote || got.From != orchestrator.Name || got.At.IsZero() {
					t.Errorf("the note on %s is %+v", id, got)
				}
				given := w.now()
				w.must(w.book.GiveNote(id, n, "one", given, satelle))
				w.must(w.book.GiveNote(id, n, "two", given.Add(time.Hour), satelle))
				w.must(w.book.Restart())
				if it := w.item(id); !it.wish(n).Given.Equal(given) {
					t.Errorf("the note on %s was given at %v, and not %v", id, it.wish(n).Given, given)
				}
				w.refused(w.book.AnswerWish(n, "I do", writer), "nobody answers it")
				w.refused(w.book.DeclineWish(n, "all", "no", orchestrator), "nobody answers it")
			}
			w.refused(w.book.GiveNote("plain", asked[0], "one", w.now(), satelle), "has no note")
			_, state := w.fold()
			var open []uint64
			for _, u := range UnansweredWishes(state)[waits:] {
				open = append(open, u.ID)
			}
			if !slices.Equal(open, asked) {
				t.Errorf("%v wait for the orchestrator, and not %v", open, asked)
			}
		})
	}
}
