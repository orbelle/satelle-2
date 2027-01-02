package engine

import (
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

var talker = Actor{Name: "satelle", Kind: ledger.KindSatelle}

func talked(t *testing.T, turns, talks int) *world {
	t.Helper()
	set := requests(t)
	set.Requests = &Requests{Workflow: "request", Talk: &Talk{Agent: "planner", Skill: "sort", Turns: turns, Talks: talks}}
	set.Roles = map[string][]string{"asks": {RightAsk, RightFollow}, "keeps": {RightAsk, RightSee, RightChange, RightManage}, "looks": {RightSee}, "words": {RightAsk, RightSee}}
	set.People = map[string][]string{"ann": {"keeps"}, "cy": {"asks"}, "di": {"words"}, "eve": {"looks"}}
	return newWorld(t, set)
}

func (w *world) wishes(id, by string) {
	w.t.Helper()
	w.write(id, "story.txt", id)
	w.must(w.book.Create(id, Created{Title: id, Category: "request"}, w.person(by)))
}

func (w *world) tells(id, text string, drafts ...NewStory) {
	w.t.Helper()
	turn, err := w.book.TalkBegin(id, w.item(id).Talk.Open, "talk-1", "planner", "", talker)
	w.must(err)
	w.must(w.book.TalkAnswer(id, turn, text, drafts, talker))
}

func TestATalkIsKeptInItsOrderInTheLedgerOfTheRequest(t *testing.T) {
	t.Parallel()
	w := talked(t, 9, 9)
	w.wishes("req_1", "cy")
	w.must(w.book.Say("req_1", "I want a bell", w.person("cy")))
	w.refused(w.book.Say("req_1", "and a mat", w.person("ann")), "has not answered the last word")
	w.tells("req_1", "How loud?")
	w.must(w.book.Say("req_1", "very", w.person("ann")))
	word := w.item("req_1").Talk.Open
	turn, err := w.book.TalkBegin("req_1", word, "talk-2", "planner", "", talker)
	w.must(err)
	w.must(w.book.TalkLapse("req_1", turn, "stopped", talker))
	w.refused(w.book.TalkAnswer("req_1", turn, "late", nil, talker), "is over")
	turn, err = w.book.TalkBegin("req_1", word, "talk-3", "planner", "", talker)
	w.must(err)
	w.must(w.book.TalkFail("req_1", turn, "it broke", talker))
	it := w.item("req_1")
	var got []string
	for _, l := range it.Talk.Lines {
		got = append(got, l.By+": "+l.Text)
	}
	if want := []string{"cy: I want a bell", "planner: How loud?", "ann: very", "planner: it broke"}; !slices.Equal(got, want) || !it.Talk.Lines[3].Failed || it.Talk.Open != 0 || it.Step != "sort" {
		t.Errorf("the talk is %q at %s, and not %q", got, it.Step, want)
	}
	var kept []string
	events, _ := w.store.Read(0)
	for _, e := range events {
		if e.Subject == "req_1" && e.Operation != OpCreated {
			kept = append(kept, e.Operation)
		}
	}
	if want := []string{OpTalkSaid, OpTalkBegun, OpTalkAnswered, OpTalkSaid, OpTalkBegun, OpTalkLapsed, OpTalkBegun, OpTalkFailed}; !slices.Equal(kept, want) {
		t.Errorf("the ledger of the request holds %q, and not %q", kept, want)
	}
}

func TestOnlyWhoeverRaisedTheRequestOrMayChangeWritesInItsTalk(t *testing.T) {
	t.Parallel()
	w := talked(t, 9, 9)
	w.wishes("req_1", "cy")
	w.create("sto_1", Created{Title: "a chore", Category: "chore"})
	w.refused(w.book.Say("req_1", "mine too", w.person("di")), "di is neither")
	w.refused(w.book.Say("req_1", "mine too", w.person("eve")), "this needs the right ask")
	w.refused(w.book.Say("req_1", "for cy", Client("Claude for cy", "cy")), "only a person talks")
	w.refused(w.book.Say("sto_1", "a word", w.person("ann")), "is no request")
	w.refused(w.book.TalkAnswer("req_1", 1, "I am the agent", nil, w.person("ann")), "only Satelle gives the answers")
	w.must(w.book.Say("req_1", "my own", w.person("cy")))
	w.tells("req_1", "yes")
	w.must(w.book.Say("req_1", "from the keeper", w.person("ann")))

	w.must(w.book.Member(staff.Joined, staff.Membership{Who: "monitor", Role: "asks", Service: true}, w.person("ann")))
	w.must(w.book.Alert("req_2", Alert{Title: "Full", Text: "95 %", Count: 1}, w.person("monitor")))
	w.refused(w.book.Say("req_2", "about my alert", w.person("monitor")), "monitor is a service")
	w.must(w.book.Say("req_2", "what is full?", w.person("ann")))

	set := requests(t)
	set.Requests = &Requests{Workflow: "request"}
	silent := newWorld(t, set)
	silent.asked("req_1")
	silent.refused(silent.book.Say("req_1", "a word", owner), "names no agent to talk with")
}

func TestATalkTakesNoMoreWordsInADayThanTheFactoryAllows(t *testing.T) {
	t.Parallel()
	w := talked(t, 2, 1)
	w.wishes("req_1", "cy")
	w.wishes("req_2", "cy")
	says := func(id, by string) error {
		err := w.book.Say(id, "a word", w.person(by))
		if err == nil {
			w.tells(id, "an answer")
		}
		w.pass(time.Hour)
		return err
	}
	w.must(says("req_1", "cy"))
	w.refused(says("req_2", "cy"), "cy talked about 1 requests in 24 hours, and may begin with another at 2026-12-23 09:00:00 UTC")
	w.must(says("req_1", "ann"))
	w.refused(says("req_1", "cy"), "this talk had its 2 words in 24 hours, and takes the next one at 2026-12-23 09:00:00 UTC")
	w.pass(20 * time.Hour)
	w.must(says("req_2", "cy"))
	w.refused(says("req_1", "cy"), "cy talked about 1 requests")
	w.must(says("req_1", "ann"))
}

func TestADraftIsChangedInWordsAndRaisedOnceByWhoeverMayChange(t *testing.T) {
	t.Parallel()
	w := talked(t, 9, 9)
	w.wishes("req_1", "cy")
	drafted := func(drafts ...NewStory) {
		t.Helper()
		w.must(w.book.Say("req_1", "draft it", w.person("cy")))
		w.tells("req_1", "here", drafts...)
	}
	at := func(id string) uint64 {
		t.Helper()
		all := w.item("req_1").Talk.Drafts
		i := slices.IndexFunc(all, func(d Draft) bool { return d.ID == id })
		if i < 0 {
			t.Fatalf("there is no draft %s in %+v", id, all)
		}
		return all[i].Worded
	}
	drafted(aChore("sto_0", "child"))
	drafted(aChore("sto_1", "child"), aChore("sto_2", "site"))
	w.refused(w.book.RaiseDraft("req_1", "sto_0", 1, w.person("ann")), "sto_0 is none of the drafts")
	first := at("sto_1")
	w.refused(w.book.WordDraft("req_1", "sto_1", first, "x", "y", w.person("di")), "di is neither")
	w.refused(w.book.WordDraft("req_1", "sto_1", first, " ", "y", w.person("cy")), "needs a title")
	w.must(w.book.WordDraft("req_1", "sto_1", first, "A loud bell", "AC1: it rings", w.person("cy")))
	w.refused(w.book.RaiseDraft("req_1", "sto_1", first, w.person("ann")), "was changed in the drafts since")
	w.refused(w.book.RaiseDraft("req_1", "sto_1", at("sto_1"), w.person("cy")), "this needs the right change")
	if _, state := w.fold(); state.Items["sto_1"] != nil {
		t.Fatal("a draft is a story before it was raised")
	}
	w.must(w.book.RaiseDraft("req_1", "sto_1", at("sto_1"), w.person("ann")))
	w.refused(w.book.RaiseDraft("req_1", "sto_1", at("sto_1"), w.person("ann")), "was raised from the drafts already")
	if it := w.item("sto_1"); it.Title != "A loud bell" || it.Text != "AC1: it rings" || it.Repository != "child" || !slices.Equal(it.From, []string{"req_1"}) || it.Raised.By != "ann" {
		t.Errorf("the story is not the draft as it was changed: %+v", it)
	}
	unworded := aChore("sto_3", "child")
	unworded.Text = "It rusts."
	drafted(unworded)
	_, state := w.fold()
	it := w.item("req_1")
	if open := state.Drafts(&it); len(open) != 1 || open[0].ID != "sto_3" || len(it.Talk.Drafts) != 2 {
		t.Errorf("after new drafts the talk holds %+v", it.Talk.Drafts)
	}
}
