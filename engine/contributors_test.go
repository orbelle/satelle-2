package engine

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func shared(source string) *Set {
	set := staffed(source)
	set.Roles["writer"] = []string{RightContribute}
	set.People = map[string][]string{"ann": {"keeper"}, "bo": {"owner", "writer"}, "cy": {"user"}, "di": {"owner", "writer"}, "flo": {"only-change"}, "gus": {"only-see"}, "hal": {"only-ask"}}
	return set
}

func (w *world) lets(names []string, ids ...string) {
	w.t.Helper()
	for _, id := range ids {
		for _, name := range names {
			w.must(w.book.Contributor(id, name, false, w.person("ann")))
		}
	}
}

func TestAContributorOrWhoeverMayChangeAddsAndTakesOutContributorsAndTheLedgerSaysWho(t *testing.T) {
	t.Parallel()
	w := newWorld(t, shared("one"))
	person := w.person
	w.must(w.book.Create("sto_ann", Created{}, person("ann")))
	w.must(w.book.Create("sto_cy", Created{}, person("cy")))
	w.must(w.book.Create("sto_client", Created{}, Client("Claude for bo", "bo")))
	w.must(w.book.Create("sto_script", Created{}, satelle))
	w.must(w.book.Create("sto_hal", Created{}, person("hal")))
	are := func(id string, want ...string) {
		t.Helper()
		it := w.item(id)
		if got := it.Contributors(); !slices.Equal(got, want) {
			t.Errorf("%s has the contributors %q, and not %q", id, got, want)
		}
	}
	are("sto_ann", "ann")
	are("sto_cy", "cy")
	are("sto_client", "bo")
	are("sto_script")

	changes := func(id, who string, out bool, by Actor, role string) {
		t.Helper()
		w.must(w.book.Contributor(id, who, out, by))
		e := w.store.events[len(w.store.events)-1]
		op := OpContributorAdded
		if out {
			op = OpContributorRemoved
		}
		var said struct{ Who string }
		w.must(json.Unmarshal([]byte(e.Evidence), &said))
		if got := roleOf(t, w.store); e.Operation != op || e.Subject != id || e.Actor != by.Name || e.ActorKind != by.Kind || said.Who != who || got != role {
			t.Errorf("the ledger says %+v by the role %q, and not that %s as %q did it to %s", e, got, by.Name, role, who)
		}
	}
	changes("sto_ann", "bo", false, person("ann"), "keeper")
	changes("sto_ann", "di", false, person("bo"), "writer")
	changes("sto_ann", "bo", true, person("di"), "writer")
	changes("sto_ann", "gus", false, person("flo"), "only-change")
	changes("sto_ann", "bo", false, orchestrator, Orchestrator)
	are("sto_ann", "ann", "di", "gus", "bo")
	changes("sto_cy", "bo", false, person("cy"), "user")
	changes("sto_cy", "bo", true, Client("Claude for cy", "cy"), "user")
	are("sto_cy", "cy")

	before := len(w.store.events)
	for want, err := range map[string]error{
		"there is no item sto_none":                               w.book.Contributor("sto_none", "bo", false, person("ann")),
		"\"eve\" is not one of the people of this factory":        w.book.Contributor("sto_ann", "eve", false, person("ann")),
		"\"\" is not one of the people of this factory":           w.book.Contributor("sto_script", "", false, person("ann")),
		"di contributes to sto_ann already":                       w.book.Contributor("sto_ann", "di", false, person("ann")),
		"ann contributes to sto_ann already":                      w.book.Contributor("sto_ann", "ann", false, person("ann")),
		"ann raised sto_ann, and stays a contributor":             w.book.Contributor("sto_ann", "ann", true, person("ann")),
		"\"cy\" does not contribute to sto_ann":                   w.book.Contributor("sto_ann", "cy", true, person("ann")),
		"\"\" does not contribute to sto_script":                  w.book.Contributor("sto_script", "", true, person("ann")),
		"this needs the right change, and cy has it by none":      w.book.Contributor("sto_ann", "cy", false, person("cy")),
		"this needs the right change, and di has it by none":      w.book.Contributor("sto_cy", "di", false, person("di")),
		"this needs the right change, and hal has it by none":     w.book.Contributor("sto_hal", "bo", false, person("hal")),
		"this needs the right change, and coder has no role":      w.book.Contributor("sto_ann", "cy", false, Actor{Name: "coder", Kind: ledger.KindAgent}),
		"this needs the right change, and Claude for cy acts for": w.book.Contributor("sto_ann", "cy", false, Client("Claude for cy", "cy")),
	} {
		w.refused(err, want)
	}
	if len(w.store.events) != before {
		t.Error("what was refused is in the ledger")
	}

	w.must(w.book.Move("sto_ann", "burnt", "", "", person("bo")))
	changes("sto_ann", "di", true, person("ann"), "keeper")
	w.must(w.book.Create("sto_bag", Created{Workflow: "parcel"}, person("ann")))
	offer := w.due(KindOffer, "")[0]
	offer.Item = "tsk_1"
	w.must(w.book.Start(offer, person("ann")))
	are("tsk_1")
	w.refused(w.book.Contributor("tsk_1", "bo", false, person("ann")), "tsk_1 is a task, and only a story has contributors")
}

func TestWhoeverContributesChangesOnlyTheirOwnStories(t *testing.T) {
	t.Parallel()
	w := rostered(t, true)
	w.lets([]string{"only-contribute", "only-see"}, "plain", "old", "held", "asked", "bagged", "written", "told", "doubted", "signed")
	for _, id := range []string{"plain", "old", "held", "asked"} {
		id := id + "-other"
		w.must(w.book.Create(id, Created{Workflow: "letter"}, w.person("ann")))
	}
	w.must(w.book.Pause("held-other", "", time.Time{}, "not now", w.person("ann")))
	w.must(w.book.Move("asked-other", "yard", "", "", w.person("ann")))
	w.must(w.book.Do(w.due(KindPerson, "asked-other")[0], satelle, ""))
	for _, id := range []string{"plain", "plain-other"} {
		w.entry(id, FindingUnchecked, "no quill to try it")
	}
	_, err := w.book.Apply(staffed("four"), w.person("ann"))
	w.must(err)

	acts := map[string]struct {
		item string
		do   func(b *Book, id string, by Actor) error
	}{
		"reword": {"plain", func(b *Book, id string, by Actor) error { return b.Reword(id, Created{Title: "t"}, by) }},
		"reword since": {"plain", func(b *Book, id string, by Actor) error {
			it := w.item(id)
			return b.RewordSince(id, it.Said(), Created{Title: "t"}, by)
		}},
		"move": {"plain", func(b *Book, id string, by Actor) error { return b.Move(id, "yard", "", "", by) }},
		"move since": {"plain", func(b *Book, id string, by Actor) error {
			return b.MoveSince(id, w.item(id).EnteredBy, "yard", "", "", by)
		}},
		"adopt":  {"old", func(b *Book, id string, by Actor) error { return b.Adopt(id, "", "", by) }},
		"hold":   {"plain", func(b *Book, id string, by Actor) error { return b.Pause(id, "", time.Time{}, "why", by) }},
		"unhold": {"held", func(b *Book, id string, by Actor) error { return b.Unpause(id, "", by) }},
		"answer an entry of a review": {"plain", func(b *Book, id string, by Actor) error {
			return b.Settle(w.item(id).Entries[0].ID, "it writes", by)
		}},
	}
	answers := func(b *Book, id string, by Actor) error {
		for _, open := range w.item(id).Open {
			return b.Finish(open.Answer(Passed, ""), by)
		}
		return nil
	}
	bo := w.person("only-contribute")
	of := Client("Claude for bo", "only-contribute")
	const lacks = "this needs the right change, and "
	for name, act := range acts {
		for _, by := range []Actor{bo, of} {
			b, store := w.copy()
			if err := act.do(b, act.item, by); err != nil {
				t.Errorf("%s of their own story by %s: %v", name, by.Name, err)
			} else if got := roleOf(t, store); got != "only-contribute" {
				t.Errorf("%s by %s is done as %q", name, by.Name, got)
			}
			b, store = w.copy()
			w.refused(act.do(b, act.item+"-other", by), lacks+by.Name)
			if len(store.events) != len(w.store.events) {
				t.Errorf("%s of a story of somebody else is in the ledger", name)
			}
		}
		b, _ := w.copy()
		w.refused(act.do(b, act.item, w.person("only-see")), lacks+"only-see")
		b, _ = w.copy()
		w.must(b.Contributor(act.item, "only-contribute", true, w.person("ann")))
		w.refused(act.do(b, act.item, bo), lacks+"only-contribute")
	}
	b, store := w.copy()
	w.must(answers(b, "asked", bo))
	if got := roleOf(t, store); got != "only-contribute" {
		t.Errorf("a gate is answered as %q", got)
	}
	b, _ = w.copy()
	w.refused(answers(b, "asked-other", bo), lacks+"only-contribute")
	b, _ = w.copy()
	w.refused(answers(b, "asked", of), "is for the person owner to answer")

	asks := w.question("signed").ID
	b, store = w.copy()
	w.must(b.Reply(asks, "yes", "why", bo))
	if got := roleOf(t, store); got != "only-contribute" {
		t.Errorf("the question of a gate is answered as %q", got)
	}
	b, _ = w.copy()
	w.must(b.Revise("signed", Revision{ID: "two"}, satelle))
	w.refused(b.Reply(asks, "yes", "why", bo), "is closed")
	w.must(b.Contributor("signed", "only-contribute", true, w.person("ann")))
	w.refused(b.Reply(asks, "yes", "why", bo), lacks+"only-contribute")
	b, _ = w.copy()
	w.must(b.Contributor("signed", "only-contribute", true, w.person("ann")))
	w.refused(b.Reply(asks, "yes", "why", bo), lacks+"only-contribute")

	b, _ = w.copy()
	w.must(b.Create("new", Created{}, bo))
	w.must(b.Move("new", "yard", "", "", bo))
	_, _, err = b.Request("asks", Created{Title: "t"}, bo)
	w.must(err)

	b, store = w.copy()
	offer := w.due(KindOffer, "")[0]
	offer.Item = "tsk_new"
	newID := func() (string, error) { return "tsk_new", nil }
	for name, do := range map[string]func() error{
		"try":   func() error { return b.Try("new", Created{}, staffed("three"), bo) },
		"order": func() error { return b.Order([]string{"plain"}, bo) },
		"tag": func() error {
			_, err := b.Tag([]string{"plain"}, []string{"epic:web"}, nil, bo)
			return err
		},
		"start a queue":   func() error { return b.Start(offer, bo) },
		"start a remote":  func() error { return b.StartRemote("rem_2", "far", "", bo) },
		"stop a remote":   func() error { return b.EndRemote("rem_1", Ending{}, bo) },
		"switch remotes":  func() error { return b.SwitchRemotes(false, "", bo) },
		"hold a schedule": func() error { return b.HoldSchedule("dust", "why", bo) },
		"start a schedule": func() error {
			_, err := b.StartSchedule("dust", "", nil, newID, bo)
			return err
		},
		"ask the operator": func() error {
			_, err := b.Ask("plain", *toDo(), bo)
			return err
		},
		"pass an action":     func() error { return b.Release(w.called("doubted").ID, "why", bo) },
		"withdraw an action": func() error { return b.Withdraw(w.called("doubted").ID, "why", bo) },
		"write a message": func() error {
			_, err := b.WriteMessage("written", "a word", bo)
			return err
		},
		"add oneself to the story of somebody else": func() error { return b.Contributor("plain-other", "only-contribute", false, bo) },
	} {
		if err := do(); err == nil || !strings.Contains(err.Error(), lacks+"only-contribute") {
			t.Errorf("%s with the right contribute alone: %v", name, err)
		}
	}
	w.refused(b.Reply(w.called("told").ID, "1", "", bo), "this needs the right answer")
	if len(store.events) != len(w.store.events) {
		t.Error("what was refused is in the ledger")
	}
}

func TestARefusalNamesTheRightAndWhoCanAddTheMemberToTheStory(t *testing.T) {
	t.Parallel()
	w := newWorld(t, shared("one"))
	w.must(w.book.Create("sto_1", Created{}, w.person("cy")))
	w.must(w.book.Create("sto_2", Created{}, satelle))
	w.must(w.book.Create("sto_3", Created{}, w.person("hal")))
	w.lets([]string{"di"}, "sto_1")
	refused := func(id, name, want string) {
		t.Helper()
		by := w.person(name)
		err := w.book.Move(id, "yard", "", "", by)
		if err == nil || err.Error() != want {
			t.Errorf("%s at %s is told %q, and not %q", name, id, err, want)
		}
		applied, state := w.fold()
		if may := applied.MayWork(by, state.Items[id]); may == nil || may.Error() != want {
			t.Errorf("%s is told beforehand %v, and not %q", name, may, want)
		}
	}
	const only = "this needs the right change, and bo has it by none of their roles (owner, writer); the right contribute holds only for the stories that they contribute to, and "
	refused("sto_1", "bo", only+"cy or di or ann or flo can add them to sto_1")
	refused("sto_2", "bo", only+"ann or flo can add them to sto_2")
	refused("sto_3", "bo", only+"ann or flo can add them to sto_3")
	refused("sto_1", "cy", "this needs the right change, and cy has it by none of their roles (user)")

	set := shared("two")
	set.Roles["keeper"] = []string{RightManage}
	delete(set.People, "flo")
	_, err := w.book.Apply(set, w.person("ann"))
	w.must(err)
	refused("sto_2", "bo", only+"the orchestrator can add them to sto_2")
}

func TestAServiceNeitherContributesToAStoryNorAddsAnybody(t *testing.T) {
	t.Parallel()
	set := shared("one")
	set.Requests = &Requests{Workflow: "letter"}
	w := newWorld(t, set)
	w.must(w.book.Member(staff.Joined, staff.Membership{Who: "monitor", Role: "keeper", Service: true}, w.person("ann")))
	w.alerts("sto_1", Alert{Title: "The disk is full", Text: "95 %", Mark: "disk"}, w.person("monitor"))
	w.must(w.book.Create("sto_2", Created{}, w.person("ann")))
	w.refused(w.book.Contributor("sto_2", "monitor", false, w.person("ann")), "monitor is a service, and only a person contributes to a story")
	w.refused(w.book.Contributor("sto_1", "bo", false, w.person("monitor")), "this needs the right change")
	err := w.book.Pause("sto_1", "", time.Time{}, "not now", w.person("bo"))
	w.refused(err, "can add them to sto_1")
	if strings.Contains(err.Error(), "monitor") {
		t.Errorf("a service is named as one who can add somebody: %v", err)
	}
}
