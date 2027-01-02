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

func staffed(source string) *Set {
	set := &Set{Source: source, Rules: Rules{Default: "letter"},
		Workflows: map[string]Workflow{
			"letter": {Name: "letter", Start: "inbox", Waits: "yard",
				Steps:  map[string]Step{"inbox": {}, "desk": {Gates: [][]string{{"sign"}}, Pass: "yard"}, "yard": {Person: "owner", Pass: "sent"}, "sent": {End: true}, "burnt": {End: true}},
				Routes: []Route{{From: []string{"inbox"}, To: "yard"}, {From: []string{"inbox"}, To: "desk"}, {From: []string{"inbox"}, To: "burnt", By: []string{"owner"}}}},
			"parcel": {Name: "parcel", Start: "bag", Steps: map[string]Step{"bag": {Queue: "post", Pass: "sent"}, "sent": {End: true}}},
			"small":  {Name: "small", Start: "first", Steps: map[string]Step{"first": {Command: "pass", Pass: "last"}, "last": {End: true, Carried: "pass"}}},
			"sweep":  {Name: "sweep", Start: "first", Steps: map[string]Step{"first": {Command: "pass", Pass: "last"}, "last": {End: true}}},
		},
		Gates:     map[string]Gate{"sign": {Person: "owner", Question: "May {item} go?", Yes: "It is sent.", No: "It stays."}},
		Queues:    map[string]Queue{"post": {Workflow: "small", Start: "person", Min: 1}},
		Schedules: map[string]Schedule{"dust": {Workflow: "sweep", Every: Duration(time.Hour), On: OnFactory, Repository: "child"}},
		Trial:     &Trials{Ends: []string{"yard"}},
		Actions:   &Actions{Do: &ActionReview{Agent: "reviewer", Skill: "judge", Refusals: 1}},
		Roles:     map[string][]string{"keeper": rights, "owner": {}, "user": {RightAsk, RightFollow}},
		Requests:  &Requests{Workflow: "letter"},
		People:    map[string][]string{"ann": {"keeper"}, "cy": {"user"}, "both": {"owner", "only-change", "keeper"}},
	}
	for _, right := range rights {
		without := slices.DeleteFunc(slices.Clone(rights), func(r string) bool { return staff.Gives([]string{r}, right) })
		set.Roles["only-"+right], set.Roles["but-"+right] = []string{right}, without
		set.People["only-"+right], set.People["but-"+right] = []string{"owner", "only-" + right}, []string{"owner", "but-" + right}
	}
	return set
}

func (w *world) person(name string) Actor {
	w.t.Helper()
	applied, _ := w.fold()
	by, named := applied.Person(name)
	if !named {
		w.t.Fatalf("%s is not one of the people", name)
	}
	return by
}

func rostered(t *testing.T, described bool) *world {
	t.Helper()
	sets := []*Set{staffed("one"), staffed("two")}
	for _, set := range sets {
		if !described {
			set.Roles = nil
		}
	}
	sets[0].Actions = &Actions{First: ForOrchestrator}
	w := newWorld(t, sets[0])
	raise := func(id, workflow string) { w.must(w.book.Create(id, Created{Workflow: workflow}, w.person("ann"))) }
	raise("old", "letter")
	raise("signed", "letter")
	w.must(w.book.Move("signed", "desk", "", "", w.person("ann")))
	w.must(w.book.Revise("signed", Revision{ID: "one"}, satelle))
	w.does(KindPerson, "signed")
	_, err := w.book.Apply(sets[1], w.person("ann"))
	w.must(err)
	for _, id := range []string{"plain", "held", "asked", "told", "doubted", "answered", "posed"} {
		raise(id, "letter")
	}
	raise("bagged", "parcel")
	w.must(w.book.Pause("held", "", time.Time{}, "not now", w.person("ann")))
	w.must(w.book.Move("asked", "yard", "", "", w.person("ann")))
	w.must(w.book.Do(w.due(KindPerson, "asked")[0], satelle, ""))
	_, err = w.book.Ask("told", *toDecide(), w.person("ann"))
	w.must(err)
	action, err := w.book.Ask("answered", *toDecide(), w.person("ann"))
	w.must(err)
	w.must(w.book.Reply(action, "1", "", w.person("ann")))
	_, err = w.book.Ask("posed", *toDo(), orchestrator)
	w.must(err)
	w.must(w.book.Revise("doubted", Revision{ID: "one"}, satelle))
	_, err = w.book.Ask("doubted", *toDo(), w.person("ann"))
	w.must(err)
	review := w.due(KindCold, "doubted")[0]
	w.must(w.book.Do(review, satelle, "host-1"))
	said := review.Answer(Failed, "the coder can do it")
	said.Session = "another"
	w.must(w.book.Finish(said, satelle))
	w.must(w.book.Create("written", Created{Workflow: "letter", Origin: Origin{Source: "mail", Name: "eve"}}, w.person("ann")))
	for range 2 {
		_, err = w.book.WriteMessage("written", "a word", w.person("ann"))
		w.must(err)
	}
	taken, err := w.book.TakeMessage("mail", satelle)
	w.must(err)
	w.must(w.book.MessageSent(taken.ID, "", satelle))
	w.leaves("written", "Hold it", w.person("ann"))
	return w
}

func roleOf(t *testing.T, w *memory) string {
	t.Helper()
	var said struct{ ByRole string }
	if err := json.Unmarshal([]byte(w.events[len(w.events)-1].Evidence), &said); err != nil {
		t.Fatal(err)
	}
	return said.ByRole
}

func (w *world) copy() (*Book, *memory) {
	w.t.Helper()
	store := &memory{events: slices.Clone(w.store.events)}
	book, err := Open(store, "copy", w.now)
	w.must(err)
	return book, store
}

func TestCheckRefusesRolesThatLeaveAPersonOrTheFactoryWithoutRights(t *testing.T) {
	t.Parallel()
	for want, c := range map[string]struct{ roles, people map[string][]string }{
		"": {map[string][]string{"user": {"ask"}, "admin": rights}, map[string][]string{"ann": {"admin"}, "bo": {"user"}, "cy": {}}},
		`roles.user: "aks" is not a right: the rights are ask, follow, see, contribute, change, answer, manage`: {map[string][]string{"user": {"aks"}, "admin": rights}, map[string][]string{"ann": {"admin"}}},
		`people.bo: role "usr" is not described under roles`:                                                    {map[string][]string{"admin": rights}, map[string][]string{"ann": {"admin"}, "bo": {"usr"}}},
		"nobody has a role with the right manage":                                                               {map[string][]string{"user": {"ask"}, "admin": rights}, map[string][]string{"bo": {"user"}}},
		"roles.orchestrator: the program fixes what the orchestrator may do":                                    {map[string][]string{"orchestrator": {"ask"}, "admin": rights}, map[string][]string{"ann": {"admin"}}},
	} {
		set := far()
		set.Roles, set.People = c.roles, c.people
		if _, err := Check(set); want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("check says %v, and not %q", err, want)
		}
	}
	set := far()
	set.People = map[string][]string{"ann": {"anything"}}
	if _, err := Check(set); err != nil {
		t.Errorf("a factory that describes no role is refused: %v", err)
	}
}

func TestEachActNeedsItsRightAndTheLedgerNamesTheRole(t *testing.T) {
	t.Parallel()
	w, free := rostered(t, true), rostered(t, false)
	for _, w := range []*world{w, free} {
		w.entry("plain", FindingUnchecked, "no quill to try it")
	}
	newID := func() (string, error) { return "tsk_new", nil }
	acts := []struct {
		name, right string
		do          func(w *world, b *Book, by Actor) error
	}{
		{"raise", RightAsk, func(_ *world, b *Book, by Actor) error { return b.Create("new", Created{}, by) }},
		{"request", RightAsk, func(_ *world, b *Book, by Actor) error {
			_, _, err := b.Request("new", Created{Title: "t"}, by)
			return err
		}},
		{"try", RightChange, func(_ *world, b *Book, by Actor) error { return b.Try("new", Created{}, staffed("three"), by) }},
		{"reword", RightChange, func(_ *world, b *Book, by Actor) error { return b.Reword("plain", Created{Title: "t"}, by) }},
		{"reword since", RightChange, func(w *world, b *Book, by Actor) error {
			it := w.item("plain")
			return b.RewordSince("plain", it.Said(), Created{Title: "t"}, by)
		}},
		{"describe", RightChange, func(_ *world, b *Book, by Actor) error { return b.Describe("plain", "small", nil, by) }},
		{"tag", RightChange, func(_ *world, b *Book, by Actor) error {
			_, err := b.Tag([]string{"plain"}, []string{"epic:web"}, nil, "", by)
			return err
		}},
		{"revise", RightChange, func(_ *world, b *Book, by Actor) error { return b.Revise("plain", Revision{ID: "r"}, by) }},
		{"move", RightChange, func(_ *world, b *Book, by Actor) error { return b.Move("plain", "yard", "", "", by) }},
		{"move since", RightChange, func(w *world, b *Book, by Actor) error {
			return b.MoveSince("plain", w.item("plain").EnteredBy, "yard", "", "", by)
		}},
		{"adopt", RightChange, func(_ *world, b *Book, by Actor) error { return b.Adopt("old", "", "", by) }},
		{"hold", RightChange, func(_ *world, b *Book, by Actor) error { return b.Pause("plain", "", time.Time{}, "why", by) }},
		{"unhold", RightChange, func(_ *world, b *Book, by Actor) error { return b.Unpause("held", "", by) }},
		{"order", RightChange, func(_ *world, b *Book, by Actor) error { return b.Order([]string{"plain"}, by) }},
		{"ask the operator", RightChange, func(_ *world, b *Book, by Actor) error {
			_, err := b.Ask("plain", *toDo(), by)
			return err
		}},
		{"pass an action", RightChange, func(w *world, b *Book, by Actor) error { return b.Release(w.called("doubted").ID, "why", by) }},
		{"withdraw an action", RightChange, func(w *world, b *Book, by Actor) error { return b.Withdraw(w.called("doubted").ID, "why", by) }},
		{"take an action back from the operator", RightChange, func(w *world, b *Book, by Actor) error {
			return b.Recall(w.called("posed").ID, "why", by)
		}},
		{"start a queue", RightChange, func(w *world, b *Book, by Actor) error {
			a := w.due(KindOffer, "")[0]
			a.Item = "tsk_new"
			return b.Start(a, by)
		}},
		{"take a queue that is offered", RightChange, func(w *world, b *Book, by Actor) error {
			a := w.due(KindOffer, "")[0]
			a.Item = "tsk_new"
			return b.Do(a, by, "")
		}},
		{"answer a gate", RightChange, func(w *world, b *Book, by Actor) error {
			for _, open := range w.item("asked").Open {
				return b.Finish(open.Answer(Passed, ""), by)
			}
			return nil
		}},
		{"answer the question of a gate", RightChange, func(w *world, b *Book, by Actor) error { return b.Reply(w.question("signed").ID, "yes", "why", by) }},
		{"pass on the question of a gate", RightChange, func(w *world, b *Book, by Actor) error {
			return b.Release(w.question("signed").ID, "yes It is safe.", by)
		}},
		{"start a schedule", RightChange, func(_ *world, b *Book, by Actor) error {
			_, err := b.StartSchedule("dust", "", nil, newID, by)
			return err
		}},
		{"hold a schedule", RightChange, func(_ *world, b *Book, by Actor) error { return b.HoldSchedule("dust", "why", by) }},
		{"say what was seen", RightChange, func(_ *world, b *Book, by Actor) error {
			return b.Act(RightChange, "host.seen", "", struct{}{}, by)
		}},
		{"write a message", RightChange, func(_ *world, b *Book, by Actor) error {
			_, err := b.WriteMessage("written", "another word", by)
			return err
		}},
		{"leave the orchestrator a message", RightAsk, func(_ *world, b *Book, by Actor) error {
			_, err := b.Tell("plain", "Hold it", by)
			return err
		}},
		{"answer a message to the orchestrator", RightChange, func(w *world, b *Book, by Actor) error {
			return b.AnswerWish(w.item("written").Wishes[0].ID, "It is held", by)
		}},
		{"decline a message to the orchestrator", RightChange, func(w *world, b *Book, by Actor) error {
			return b.DeclineWish(w.item("written").Wishes[0].ID, "plain", "It is needed", by)
		}},
		{"answer an entry of a review", RightChange, func(w *world, b *Book, by Actor) error {
			return b.Settle(w.item("plain").Entries[0].ID, "it writes", by)
		}},
		{"receive a message", RightChange, func(_ *world, b *Book, by Actor) error {
			_, err := b.ReceiveMessage("written", Message{From: "eve", To: "us", Way: "mail", WayID: "1", Text: "a word"}, by)
			return err
		}},
		{"take a message", RightChange, func(_ *world, b *Book, by Actor) error {
			_, err := b.TakeMessage("mail", by)
			return err
		}},
		{"say that a message was delivered", RightChange, func(w *world, b *Book, by Actor) error {
			return b.MessageDelivered(w.item("written").Messages[0].ID, by)
		}},
		{"say that a message failed", RightChange, func(w *world, b *Book, by Actor) error {
			return b.MessageFailed(w.item("written").Messages[0].ID, "no such address", by)
		}},
		{"answer an action", RightAnswer, func(w *world, b *Book, by Actor) error { return b.Reply(w.called("told").ID, "1", "", by) }},
		{"take an answer back", RightAnswer, func(w *world, b *Book, by Actor) error {
			_, err := b.TakeBack(w.item("answered").Given[0].Event, "", by)
			return err
		}},
		{"let a request in", RightManage, func(_ *world, b *Book, by Actor) error {
			_, _, err := b.LetIn("new", Created{Title: "t"}, by)
			return err
		}},
		{"apply", RightManage, func(_ *world, b *Book, by Actor) error {
			set := staffed("three")
			if err := b.MayBring(set, Brought{}, by); err != nil {
				return err
			}
			_, err := b.Bring(set, Brought{}, "", by)
			return err
		}},
	}
	for _, act := range acts {
		b, store := w.copy()
		if err := act.do(w, b, w.person("only-"+act.right)); err != nil {
			t.Errorf("%s with the right %s alone: %v", act.name, act.right, err)
		} else if got := roleOf(t, store); len(store.events) != len(w.store.events)+1 || got != "only-"+act.right {
			t.Errorf("%s: %d events were added, and the role is %q", act.name, len(store.events)-len(w.store.events), got)
		}
		b, store = w.copy()
		w.refused(act.do(w, b, w.person("but-"+act.right)), "this needs the right "+act.right+", and but-"+act.right)
		if len(store.events) != len(w.store.events) {
			t.Errorf("%s was refused, and is in the ledger", act.name)
		}
		if act.right == RightAnswer || act.right == RightManage {
			w.refused(act.do(w, b, orchestrator), "this needs the right "+act.right+", which only a person has")
			if len(store.events) != len(w.store.events) {
				t.Errorf("%s was refused to the orchestrator, and is in the ledger", act.name)
			}
		}
		b, store = free.copy()
		if err := act.do(free, b, free.person("cy")); act.name != "answer a gate" && act.name != "answer the question of a gate" && err != nil {
			t.Errorf("%s in a factory that describes no role: %v", act.name, err)
		} else if got := roleOf(t, store); got != "" {
			t.Errorf("%s: a factory that describes no role names %q", act.name, got)
		}
	}
	b, _ := w.copy()
	w.must(b.HoldSchedule("dust", "why", w.person("ann")))
	w.refused(b.UnholdSchedule("dust", w.person("but-change")), "the right change")
	w.must(b.UnholdSchedule("dust", w.person("only-change")))
	b, store := w.copy()
	w.must(b.Create("new", Created{}, w.person("only-change")))
	w.must(b.Move("plain", "yard", "", "", w.person("both")))
	if got := roleOf(t, store); got != "only-change" {
		t.Errorf("of two roles that have the right the ledger names %q", got)
	}
}

func (w *world) signedIn(name, kind, account string) Actor {
	w.t.Helper()
	by := Actor{Name: name, Kind: kind, SignedIn: account, Roles: []string{Orchestrator}}
	if kind == ledger.KindPerson {
		by.Roles = w.person(account).Roles
	}
	return by
}

func TestTheAccountOfTheSignInGivesTheRightAndTheLedgerNamesWhoGaveTheCommand(t *testing.T) {
	t.Parallel()
	w := rostered(t, true)
	acts := map[string]func(b *Book, by Actor) error{
		"move":  func(b *Book, by Actor) error { return b.Move("plain", "yard", "", "", by) },
		"hold":  func(b *Book, by Actor) error { return b.Pause("plain", "", time.Time{}, "why", by) },
		"order": func(b *Book, by Actor) error { return b.Order([]string{"plain"}, by) },
		"set": func(b *Book, by Actor) (err error) {
			b.View(func(applied Applied, _ State) { err = applied.MaySet(by) })
			return err
		},
		"answer an action": func(b *Book, by Actor) error { return b.Reply(w.called("told").ID, "1", "", by) },
	}
	for name, do := range acts {
		for _, kind := range []string{ledger.KindPerson, ledger.KindAgent} {
			b, store := w.copy()
			w.refused(do(b, w.signedIn("ann", kind, "cy")), "this needs the right ")
			if len(store.events) != len(w.store.events) {
				t.Errorf("%s was refused to a %s, and is in the ledger", name, kind)
			}
			err := do(b, w.signedIn("cy", kind, "ann"))
			if name == "answer an action" && kind == ledger.KindAgent {
				w.refused(err, "which only a person has")
				continue
			}
			w.must(err)
			if name == "set" {
				continue
			}
			e := store.events[len(store.events)-1]
			var said struct{ SignedIn string }
			w.must(json.Unmarshal([]byte(e.Evidence), &said))
			if len(store.events) != len(w.store.events)+1 || e.Actor != "cy" || e.ActorKind != kind || said.SignedIn != "ann" {
				t.Errorf("%s of a %s is recorded as %+v", name, kind, e)
			}
		}
	}

	b, _ := w.copy()
	w.refused(b.Move("plain", "burnt", "", "", w.signedIn("owner", ledger.KindAgent, "ann")), "is for owner, and owner is not one")
	w.refused(b.Move("plain", "burnt", "", "", w.signedIn("owner", ledger.KindPerson, "ann")), "is for owner, and owner is not one")
	w.must(b.Move("plain", "burnt", "", "", w.signedIn("cy", ledger.KindPerson, "both")))

	for _, kind := range []string{ledger.KindPerson, ledger.KindAgent} {
		b, _ := w.copy()
		w.must(b.Create("own", Created{Workflow: "letter"}, w.signedIn("bob", kind, "only-contribute")))
		w.refused(b.Move("own", "yard", "", "", w.signedIn("only-contribute", kind, "cy")), "this needs the right change")
		w.refused(b.Move("plain", "yard", "", "", w.signedIn("ann", kind, "only-contribute")), "holds only for the stories that they contribute to")
		w.must(b.Move("own", "yard", "", "", w.signedIn("bob", kind, "only-contribute")))
	}
}

func TestTheNamesInByAndPersonHoldBesideTheRights(t *testing.T) {
	t.Parallel()
	w := rostered(t, true)
	acts := map[string]func(b *Book, by Actor) error{
		"the route from inbox to burnt is for owner, and ann is not one": func(b *Book, by Actor) error { return b.Move("plain", "burnt", "", "", by) },
		"is for the person owner to answer, and ann is not": func(b *Book, by Actor) error {
			for _, open := range w.item("asked").Open {
				return b.Finish(open.Answer(Passed, ""), by)
			}
			return nil
		},
	}
	for want, do := range acts {
		b, _ := w.copy()
		w.refused(do(b, w.person("ann")), want)
		w.refused(do(b, w.person("but-change")), "this needs the right change")
		w.must(do(b, w.person("only-change")))
	}
}

func TestTheOrchestratorAndAClientNeverAnswerOrManage(t *testing.T) {
	t.Parallel()
	w := rostered(t, true)
	for role, by := range map[string]Actor{Orchestrator: orchestrator, "keeper": Client("Claude for ann", "ann")} {
		b, store := w.copy()
		for what, do := range map[string]func() error{
			"raise": func() error { return b.Create("new", Created{}, by) },
			"move":  func() error { return b.Move("plain", "yard", "", "", by) },
			"hold":  func() error { return b.Pause("old", "", time.Time{}, "why", by) },
		} {
			w.must(do())
			if got := roleOf(t, store); got != role {
				t.Errorf("%s by %s is done as %q, and not as %s", what, by.Name, got, role)
			}
		}
		w.refused(b.Reply(w.called("told").ID, "1", "", by), "the right answer")
		_, err := b.Apply(staffed("three"), by)
		w.refused(err, "the right manage")
	}
	b, store := w.copy()
	of := Client("Claude for cy", "cy")
	w.must(b.Create("new", Created{}, of))
	if got := roleOf(t, store); got != "user" {
		t.Errorf("a client of a user raises as %q", got)
	}
	w.refused(b.Move("plain", "yard", "", "", of), "this needs the right change, and Claude for cy acts for cy, who has it by none of their roles (user)")
}

func TestAnActionForTheOrchestratorFirstNeedsTheRightAnswerOnlyOnceItIsMarked(t *testing.T) {
	t.Parallel()
	set := staffed("one")
	set.Actions = &Actions{First: ForOrchestrator}
	w := newWorld(t, set)
	ann, changes, answers := w.person("ann"), w.person("only-change"), w.person("only-answer")
	asks := func(id string, by Actor) uint64 {
		t.Helper()
		w.must(w.book.Create(id, Created{}, ann))
		action, err := w.book.Ask(id, *toDecide(), by)
		w.must(err)
		return action
	}
	takes := func(id string, by Actor) error {
		it := w.item(id)
		given := it.Given
		applied, _ := w.fold()
		may := applied.MayTakeBack(by, &it, given[len(given)-1])
		_, err := w.book.TakeBack(given[len(given)-1].Event, "", by)
		if (may == nil) != (err == nil) {
			t.Errorf("%s may take back the answer of %s: %v, and is told %v", by.Name, id, may, err)
		}
		return err
	}
	may := func(id string, by Actor, want bool) {
		t.Helper()
		it := w.item(id)
		applied, _ := w.fold()
		if err := applied.MayReply(by, &it, w.called(id)); (err == nil) != want {
			t.Errorf("%s may answer the action of %s: %v", by.Name, id, err)
		}
	}
	action := asks("open", ann)
	for role, by := range map[string]Actor{Orchestrator: orchestrator, "keeper": Client("Claude for ann", "ann"), "only-change": changes, "only-answer": answers} {
		may("open", by, true)
		w.must(w.book.Reply(action, "1", "I know", by))
		if got := roleOf(t, w.store); got != role {
			t.Errorf("%s answers as %q, and not as %s", by.Name, got, role)
		}
		w.refused(w.book.Reply(action, "2", "I know", orchestrator), by.Name+" answered it first")
		w.must(takes("open", by))
		if got := roleOf(t, w.store); got != role {
			t.Errorf("%s takes the answer back as %q, and not as %s", by.Name, got, role)
		}
	}
	for _, by := range []Actor{w.person("cy"), Client("Claude for cy", "cy")} {
		may("open", by, false)
		w.refused(w.book.Reply(action, "1", "I know", by), "this needs the right change")
	}
	w.must(w.book.Release(action, "the account", orchestrator))
	own := asks("own", orchestrator)
	for id, action := range map[string]uint64{"open": action, "own": own} {
		for _, by := range []Actor{orchestrator, Client("Claude for ann", "ann"), changes} {
			may(id, by, false)
			w.refused(w.book.Reply(action, "1", "I know", by), "this needs the right answer")
		}
		may(id, answers, true)
		w.must(w.book.Reply(action, "1", "", answers))
		w.refused(takes(id, orchestrator), "this needs the right answer")
		w.refused(takes(id, changes), "this needs the right answer")
		w.must(takes(id, answers))
	}

	w.must(w.book.Create("allow", Created{}, ann))
	action, err := w.book.Ask("allow", *toAllow(), ann)
	w.must(err)
	may("allow", changes, false)
	w.refused(w.book.Reply(action, "once", "I know", changes), "this needs the right answer")
	may("allow", answers, true)
	w.must(w.book.Reply(action, "once", "", answers))
	w.refused(takes("allow", changes), "this needs the right answer")
	w.must(takes("allow", answers))
}
