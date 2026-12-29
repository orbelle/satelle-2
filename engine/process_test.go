package engine

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const howToAsk = `stories of workflow change are for those with the right manage, and %s is not one of them: ask for the change with satelle request --process "TEXT", or with the act request and process = true`

func governed(t *testing.T, source string, changes ...func(*Set)) *Set {
	t.Helper()
	set := &Set{Source: source, Repositories: []string{"child", "home"},
		Rules: Rules{Default: "letter", Rule: []Rule{{Category: "process", Workflow: "change"}}},
		Workflows: map[string]Workflow{
			"change": {Name: "change", Start: "inbox", Waits: "yard",
				Steps:  map[string]Step{"inbox": {}, "yard": {Person: "owner", Pass: "put"}, "put": {Command: "vet", Pass: "sent"}, "sent": {End: true}, "burnt": {End: true}},
				Routes: []Route{{From: []string{"inbox"}, To: "yard"}, {From: []string{"yard"}, To: "put"}, {From: []string{"*"}, To: "burnt"}}},
			"letter": {Name: "letter", Start: "inbox", Waits: "yard",
				Steps:  map[string]Step{"inbox": {}, "yard": {Command: "vet", Pass: "sent"}, "sent": {End: true}},
				Routes: []Route{{From: []string{"inbox"}, To: "yard"}}},
			"wish": {Name: "wish", Start: "read",
				Steps: map[string]Step{"read": {Agent: "reader", Skill: "read", Pass: "taken"}, "taken": {End: true}, "dropped": {End: true}}},
		},
		Roles:    map[string][]string{"keeper": rights, "maker": {RightAsk, RightFollow, RightSee, RightChange, RightAnswer}, "owner": {}, "writer": {RightContribute}, "user": {RightAsk, RightFollow}},
		People:   map[string][]string{"ann": {"keeper", "owner"}, "bo": {"maker", "owner"}, "cy": {"user"}, "di": {"writer", "owner"}},
		Requests: &Requests{Workflow: "wish", Taken: "taken", Declined: "dropped"},
		Trial:    &Trials{Ends: []string{"put"}},
		Applies:  &Applies{Workflow: "change", By: []string{"owner"}, Manage: true, Repository: "home", Branch: "main"},
	}
	for _, change := range changes {
		change(set)
	}
	return set
}

func lets(set *Set) { set.Applies.Orchestrator = true }

func ungoverned(set *Set) {
	set.Applies.Manage, set.Requests.Taken, set.Requests.Declined = false, "", ""
}

func governedWorld(t *testing.T, changes ...func(*Set)) *world {
	t.Helper()
	w := newWorld(t, nil)
	set := governed(t, "one", changes...)
	if _, err := Check(set); err != nil {
		t.Fatal(err)
	}
	w.appliedFirst(set)
	return w
}

func toProcess(title string) Created {
	return Created{Title: title, Category: "process", Repository: "home"}
}

func (w *world) asksProcess(id, text, name string) {
	w.t.Helper()
	got, _, err := w.book.Request(id, Created{Title: id, Text: text, Process: true}, w.person(name))
	w.must(err)
	if got != id {
		w.t.Fatalf("%s is raised as %s", id, got)
	}
}

func (w *world) proposes(id string, c Created, by Actor) {
	w.t.Helper()
	w.write(id, "story.txt", c.Title)
	w.must(w.book.Create(id, c, by))
}

func (w *world) carriesThrough(id string, by Actor) {
	w.t.Helper()
	w.must(w.book.Move(id, "yard", "", "", by))
	w.must(w.book.Move(id, "put", "", "", by))
}

type lead struct {
	name string
	do   func(b *Book, by Actor) error
}

func (w *world) leads() []lead {
	w.t.Helper()
	ann := w.person("ann")
	for _, id := range []string{"plain", "asked", "told", "answered", "held"} {
		w.proposes(id, toProcess(id), ann)
	}
	w.proposes("other", Created{Title: "other", Repository: "child"}, ann)
	w.must(w.book.Move("asked", "yard", "", "", ann))
	open := w.due(KindPerson, "asked")[0]
	w.must(w.book.Do(open, satelle, ""))
	action, err := w.book.Ask("told", *toDecide(), ann)
	w.must(err)
	before, err := w.book.Ask("answered", *toDecide(), ann)
	w.must(err)
	w.must(w.book.Reply(before, "1", "", ann))
	given := w.item("answered").Given[0].Event
	w.must(w.book.Pause("held", "", time.Time{}, "not now", ann))
	tried := governed(w.t, "tried", func(s *Set) {
		s.Applies.Manage, s.Requests = w.set().Applies.Manage, w.set().Requests
	})
	return []lead{
		{"raise", func(b *Book, by Actor) error { return b.Create("new", toProcess("new"), by) }},
		{"reword", func(b *Book, by Actor) error { return b.Reword("plain", toProcess("in other words"), by) }},
		{"bring another there", func(b *Book, by Actor) error { return b.Reword("other", toProcess("other"), by) }},
		{"tag", func(b *Book, by Actor) error {
			_, err := b.Tag([]string{"plain"}, []string{"a"}, nil, "", by)
			return err
		}},
		{"move", func(b *Book, by Actor) error { return b.Move("plain", "burnt", "", "", by) }},
		{"hold", func(b *Book, by Actor) error { return b.Pause("plain", "", time.Time{}, "why", by) }},
		{"take off hold", func(b *Book, by Actor) error { return b.Unpause("held", "", by) }},
		{"order", func(b *Book, by Actor) error { return b.Order([]string{"told", "plain"}, by) }},
		{"answer a gate", func(b *Book, by Actor) error { return b.Finish(open.Answer(Passed, ""), by) }},
		{"answer an action", func(b *Book, by Actor) error { return b.Reply(action, "1", "", by) }},
		{"take an answer back", func(b *Book, by Actor) error { _, err := b.TakeBack(given, "", by); return err }},
		{"try", func(b *Book, by Actor) error { return b.Try("trial", toProcess("trial"), tried, by) }},
	}
}

func TestOnlyThoseWithManageLeadAStoryThatChangesTheProcess(t *testing.T) {
	t.Parallel()
	w := governedWorld(t)
	acts := w.leads()
	ann, bo := w.person("ann"), w.person("bo")
	for _, act := range acts {
		if err := act.do(w.copied(), ann); err != nil {
			t.Errorf("ann has the right manage, and to %s says %v", act.name, err)
		}
		b := w.copied()
		if err := act.do(b, bo); err == nil || err.Error() != strings.Replace(howToAsk, "%s", "bo", 1) {
			t.Errorf("bo has not the right manage, and to %s says %v", act.name, err)
		}
		client := Client("Claude for ann", "ann")
		if err := act.do(w.copied(), client); err == nil {
			t.Errorf("an AI client of ann does this by itself: %s", act.name)
		}
	}
	w.proposes("ordinary", Created{Title: "ordinary", Repository: "child"}, bo)
	w.must(w.book.Move("ordinary", "yard", "", "", bo))
	w.carriesThrough("plain", ann)
	w.settle()
	w.at("plain", "sent")
}

func TestWhoeverContributesToAStoryOfTheProcessIsToldToAskForTheChange(t *testing.T) {
	t.Parallel()
	w := governedWorld(t)
	acts := w.leads()
	di := w.person("di")
	want := strings.Replace(howToAsk, "%s", "di", 1)
	own := w.copied()
	for _, id := range []string{"plain", "asked", "held", "other"} {
		w.must(own.Contributor(id, "di", false, w.person("bo")))
	}
	for _, act := range acts {
		switch act.name {
		case "reword", "move", "hold", "take off hold", "answer a gate":
			if err := act.do(w.copied(), di); err == nil || err.Error() != want {
				t.Errorf("di does not contribute to it, and to %s says %v", act.name, err)
			}
		case "raise", "bring another there":
		default:
			continue
		}
		if err := act.do(own, di); err == nil || err.Error() != want {
			t.Errorf("di contributes to it, and to %s says %v", act.name, err)
		}
	}
	w.must(own.Reword("other", Created{Title: "in other words", Repository: "child"}, di))
}

func TestWithoutTheSettingChangeIsEnoughForAProcessStory(t *testing.T) {
	t.Parallel()
	w := governedWorld(t, ungoverned)
	acts := w.leads()
	bo := w.person("bo")
	for _, act := range acts {
		if err := act.do(w.copied(), bo); err != nil {
			t.Errorf("to %s says %v", act.name, err)
		}
	}
	if _, _, err := w.book.Request("req_1", Created{Title: "a wish", Process: true}, bo); err != NoProcess {
		t.Errorf("a request that is marked says %v", err)
	}
	text, err := json.Marshal(w.set())
	w.must(err)
	for _, key := range []string{`"Manage"`, `"Orchestrator"`, `"Taken"`, `"Declined"`} {
		if strings.Contains(string(text), key) {
			t.Errorf("the applied set holds %s, so its version is another one than before", key)
		}
	}
}

func TestAnOrderWithoutManageLeavesTheStoriesOfTheProcessWhereTheyStand(t *testing.T) {
	t.Parallel()
	w := governedWorld(t)
	ann, bo := w.person("ann"), w.person("bo")
	for _, id := range []string{"a", "b", "c"} {
		w.must(w.book.Create(id, Created{Title: id, Repository: "child"}, ann))
	}
	w.must(w.book.Create("p", toProcess("p"), ann))
	w.must(w.book.Order([]string{"a", "p", "b", "c"}, ann))
	w.must(w.book.Order([]string{"c", "a"}, bo))
	_, state := w.fold()
	if want := []string{"c", "p", "a", "b"}; !slices.Equal(state.Line, want) {
		t.Errorf("after an order of bo the line is %v, and not %v", state.Line, want)
	}
	w.must(w.book.Order([]string{"b"}, ann))
	if _, state = w.fold(); !slices.Equal(state.Line, []string{"b"}) {
		t.Errorf("after an order of ann the line is %v", state.Line)
	}
}

func TestAStepAndTheOrchestratorRaiseAProcessStoryOnlyWhereTheSubstrateLetsThem(t *testing.T) {
	t.Parallel()
	for name, may := range map[string]bool{"no": false, "yes": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			raising := func(s *Set) {
				s.Workflows["finds"] = Workflow{Name: "finds", Start: "look", Steps: map[string]Step{
					"look": {Agent: "planner", Skill: "sort", Raises: &Raises{Workflows: []string{"change"}, Most: 1}, Pass: "found", Fail: "lost"}, "found": {End: true}, "lost": {End: true}}}
				s.Rules.Rule = append(s.Rules.Rule, Rule{Category: "find", Workflow: "finds"})
				s.Applies.Orchestrator = may
				s.Workflows["tries"] = Workflow{Name: "tries", Start: "try", Steps: map[string]Step{"try": {Command: "vet", Prime: true, Trials: 1, Pass: "tried"}, "tried": {End: true}}}
				s.Rules.Rule = append(s.Rules.Rule, Rule{Category: "try", Workflow: "tries"})
			}
			w := governedWorld(t, raising)
			ran := 0
			w.sorts(func(string) *Given {
				ran++
				return w.gives(NewStory{ID: "sto_found", Created: toProcess("found")})
			})
			w.proposes("sto_1", Created{Title: "look", Category: "find", Repository: "child"}, w.person("bo"))
			w.settle()
			it := w.item("sto_1")
			_, state := w.fold()
			raised := state.Items["sto_found"] != nil
			if want := map[bool]string{false: "lost", true: "found"}[may]; it.Step != want || raised != may || ran != 1 {
				t.Errorf("the step ran %d times, is at %s and raised a story: %t; %s", ran, it.Step, raised, it.Last.Reason)
			}
			if !may && !strings.Contains(it.Last.Reason, "are for those with the right manage") {
				t.Errorf("the step says %q", it.Last.Reason)
			}
			w.must(w.book.Create("mine", toProcess("mine"), w.person("ann")))
			w.proposes("sto_try", Created{Title: "try", Category: "try", Repository: "home"}, w.person("bo"))
			w.must(w.book.Revise("sto_try", Revision{ID: "two"}, satelle))
			w.does(KindCommand, "sto_try")
			tried := governed(t, "two", func(s *Set) {
				s.Gates = map[string]Gate{"read": {Command: "vet"}}
				s.Workflows["change"].Steps["inbox"] = Step{Gates: [][]string{{"read"}}}
			})
			triesAndLetsIn := func(b *Book) error {
				if err := b.TryFor("sto_try", "try_1", toProcess("try"), tried, satelle); err != nil {
					return err
				}
				w.must(b.Revise("try_1", Revision{ID: "two"}, satelle))
				due, err := b.Due()
				w.must(err)
				a := due[slices.IndexFunc(due, func(a Action) bool { return a.Item == "try_1" })]
				w.must(b.Do(a, satelle, "copy"))
				w.must(b.Finish(a.Answer(Passed, ""), satelle))
				return b.Admit("sto_try", "try_1", "yard", "", satelle)
			}
			for what, do := range map[string]func(*Book) error{
				"a script raises":          func(b *Book) error { return b.Create("new", toProcess("new"), satelle) },
				"a script tries":           triesAndLetsIn,
				"a script rewords":         func(b *Book) error { return b.Reword("mine", toProcess("other"), satelle) },
				"the orchestrator raises":  func(b *Book) error { return b.Create("new", toProcess("new"), orchestrator) },
				"the orchestrator moves":   func(b *Book) error { return b.Move("mine", "burnt", "", "", orchestrator) },
				"a client of ann would":    func(b *Book) error { return b.Move("mine", "burnt", "", "", Client("c", "ann")) },
				"the orchestrator can ask": func(b *Book) error { _, err := b.Ask("mine", *toDecide(), orchestrator); return err },
				"an agent of another place": func(b *Book) error {
					return b.Create("new", toProcess("new"), Actor{Name: "x", Kind: ledger.KindAgent})
				},
			} {
				want := may
				switch {
				case strings.Contains(what, "can ask"):
					want = true
				case strings.HasPrefix(what, "a client"), strings.HasPrefix(what, "an agent"):
					want = false
				}
				if err := do(w.copied()); (err == nil) != want {
					t.Errorf("%s: %v", what, err)
				}
			}
		})
	}
}

func TestTheOrchestratorNeverWidensWhatItMayDoItself(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*Set)
		wide   bool
	}{
		"it may no longer":     {func(s *Set) { s.Applies.Orchestrator = false }, true},
		"manage is taken out":  {func(s *Set) { ungoverned(s); s.Applies.Orchestrator = false }, true},
		"the table is dropped": {func(s *Set) { ungoverned(s); s.Applies = nil }, true},
		"another change":       {func(s *Set) { s.Roles["reader"] = []string{RightSee} }, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := governedWorld(t, lets)
			next := governed(t, "two", lets, c.change)
			w.must(w.book.Create("sto_1", toProcess("one"), w.person("ann")))
			w.carriesThrough("sto_1", orchestrator)
			err := w.brings(next, w.underWay("sto_1"), satelle)
			if !c.wide {
				w.must(err)
				return
			}
			w.refused(err, "this commit changes who may start a change of the process, and sto_1 was last raised, worded or moved by nobody who has the right manage")
			w.must(w.book.Create("sto_2", toProcess("two"), orchestrator))
			w.carriesThrough("sto_2", w.person("ann"))
			w.must(w.brings(next, w.underWay("sto_2"), satelle))

			w = governedWorld(t, lets)
			w.refused(w.book.Create("sto_1", toProcess("one"), w.signedIn("ann", ledger.KindPerson, "bo")), "are for those with the right manage")
			w.refused(w.book.Create("sto_1", toProcess("one"), w.signedIn("claude", ledger.KindAgent, "di")), "are for those with the right manage")
			w.must(w.book.Create("sto_1", toProcess("one"), w.signedIn("claude", ledger.KindAgent, "bo")))
			w.carriesThrough("sto_1", w.signedIn("cy", ledger.KindPerson, "ann"))
			w.must(w.brings(next, w.underWay("sto_1"), satelle))
		})
	}
}

func TestARequestAboutTheProcessStartsNothingAndHoldsNobodyUp(t *testing.T) {
	t.Parallel()
	w := governedWorld(t, func(s *Set) {
		s.Waiting = &Waiting{Min: 1, Max: 1, Last: Duration(24 * time.Hour), Window: Duration(24 * time.Hour)}
		wish := s.Workflows["wish"]
		wish.Waits = "read"
		s.Workflows["wish"] = wish
	})
	for _, id := range []string{"req_1", "req_2", "req_3"} {
		w.asksProcess(id, "less of it", "cy")
	}
	w.settle()
	if len(w.seen) != 0 {
		t.Errorf("work was started: %+v", w.seen)
	}
	due, err := w.book.Due()
	w.must(err)
	applied, state := w.fold()
	for _, view := range Views(applied, state, due, w.now(), nil) {
		for _, e := range view.Entries {
			if strings.HasPrefix(e.ID, "req_") && view.Kind != InWaiting {
				t.Errorf("%s stands under %s", e.ID, view.Kind)
			}
		}
	}
	for _, id := range []string{"req_1", "req_2", "req_3"} {
		it := w.item(id)
		if it.Step != "read" || it.Revision.ID != "" || !it.Process {
			t.Errorf("%s is %+v", id, it)
		}
		if got := Awaits(applied, state, w.now(), id); !strings.Contains(got, "somebody with the right manage") {
			t.Errorf("%s: %q", id, got)
		}
		for _, by := range []Actor{w.person("ann"), orchestrator, w.person("bo")} {
			w.refused(w.copied().Move(id, "taken", "", "", by), "")
			_, err := w.copied().Ask(id, *toDecide(), by)
			w.refused(err, "is a request about the process")
			w.refused(w.copied().Pause(id, "", time.Time{}, "why", by), "is a request about the process")
		}
	}
	if held := Holding(applied, state, w.now()); len(held) != 0 {
		t.Errorf("they are held: %+v", held)
	}
	if n := applied.Intake(state, w.now()); n.Waiting != 0 {
		t.Errorf("%d of them count as waiting", n.Waiting)
	}
	if needs := Needs(applied, state, "req_1", true, func(string) bool { return true }); len(needs) != 0 {
		t.Errorf("a request needs %v", needs)
	}
}

func talkedAndCoded(s *Set) {
	s.Requests.Talk = &Talk{Agent: "planner", Skill: "sort", Turns: 9, Talks: 9}
	s.Requests.Branches = map[string][]string{"child": {aFork}}
}

func TestARequestAboutTheProcessTakesNoCommitAndNoTalk(t *testing.T) {
	t.Parallel()
	w := governedWorld(t, talkedAndCoded)
	cy, code := w.person("cy"), handedCode()
	_, _, err := w.book.Request("req_1", Created{Title: "less", Process: true, Code: &code}, cy)
	w.refused(err, "a request about the process takes no commit")
	w.asksProcess("req_1", "less of it", "cy")
	w.refused(w.book.HandIn("req_1", code, cy), "req_1 is a request about the process")
	w.refused(w.book.Say("req_1", "and soon", cy), "req_1 is a request about the process")
	_, _, err = w.book.Request("req_2", Created{Title: "a lamp", Code: &code}, cy)
	w.must(err)
	w.must(w.book.Say("req_2", "a bright one", cy))
}

func TestADraftThatChangesTheProcessIsRaisedOnlyByThoseWithManage(t *testing.T) {
	t.Parallel()
	w := governedWorld(t, talkedAndCoded)
	bo := w.person("bo")
	_, _, err := w.book.Request("req_1", Created{Title: "a lamp"}, w.person("cy"))
	w.must(err)
	w.must(w.book.Say("req_1", "a bright one", bo))
	w.tells("req_1", "Two stories.", NewStory{ID: "sto_rule", Created: toProcess("a rule")}, NewStory{ID: "sto_lamp", Created: Created{Title: "a lamp", Repository: "child"}})
	worded := w.item("req_1").Talk.Drafts[0].Worded
	w.refused(w.book.RaiseDraft("req_1", "sto_rule", worded, bo), "are for those with the right manage")
	w.must(w.book.RaiseDraft("req_1", "sto_lamp", worded, bo))
	w.must(w.book.RaiseDraft("req_1", "sto_rule", worded, w.person("ann")))
	_, err = w.book.Tell("sto_rule", "make it shorter", bo)
	w.must(err)
}

func TestRequestsAreTakenTogetherIntoOneStoryOrDeclinedWithAReason(t *testing.T) {
	t.Parallel()
	w := governedWorld(t)
	ann := w.person("ann")
	for id, name := range map[string]string{"req_1": "cy", "req_2": "bo", "req_3": "cy", "req_4": "cy"} {
		w.asksProcess(id, "words of "+id, name)
	}
	_, _, err := w.book.Request("ordinary", Created{Title: "a lamp"}, w.person("cy"))
	w.must(err)
	next := governed(t, "two", func(s *Set) {
		wish := s.Workflows["wish"]
		wish.Steps = map[string]Step{"read": wish.Steps["read"], "used": {End: true}, "left": {End: true}}
		wish.Steps["read"] = Step{Agent: "reader", Skill: "read", Pass: "used"}
		s.Workflows["wish"], s.Requests.Taken, s.Requests.Declined = wish, "used", "left"
	})
	w.must(w.book.Create("sto_0", toProcess("other ends"), ann))
	w.carriesThrough("sto_0", ann)
	w.must(w.brings(next, w.underWay("sto_0"), satelle))
	w.asksProcess("req_5", "words of req_5", "bo")

	take := func(id string, by Actor, requests ...string) error {
		return w.book.Take(requests, id, Created{Reason: "agreed"}, by)
	}
	before := len(w.store.events)
	w.refused(take("sto_1", ann), "no request is named")
	w.refused(take("sto_1", ann, "req_1", "req_1"), "req_1 is named twice")
	w.refused(take("sto_1", ann, "req_1", "ordinary"), "ordinary is no request about the process")
	w.refused(take("sto_1", ann, "req_1", "none"), "there is no item none")
	w.refused(take("sto_1", w.person("bo"), "req_1"), RightManage)
	w.refused(take("sto_1", orchestrator, "req_1"), RightManage)
	w.refused(w.book.Decline("req_1", " ", ann), "is declined with a reason")
	w.refused(w.book.Decline("req_1", "no", w.person("bo")), RightManage)
	if len(w.store.events) != before {
		t.Fatal("something that was refused is in the ledger")
	}

	w.must(take("sto_1", ann, "req_1", "req_5"))
	if len(w.store.events) != before+1 {
		t.Errorf("taking two is %d events", len(w.store.events)-before)
	}
	it := w.item("sto_1")
	if it.Workflow != "change" || it.Repository != "home" || it.Category != "process" || it.Title != "req_1" || !slices.Equal(it.From, []string{"req_1", "req_5"}) {
		t.Errorf("the story is %+v", it)
	}
	for _, want := range []string{"req_1, asked by cy:\n\nwords of req_1", "req_5, asked by bo:\n\nwords of req_5"} {
		if !strings.Contains(it.Text, want) {
			t.Errorf("the story says %q, and not %q", it.Text, want)
		}
	}
	w.must(take("sto_2", ann, "req_2"))
	w.must(w.book.Decline("req_3", "it costs too much", ann))
	w.refused(take("sto_3", ann, "req_1"), "req_1 ended at taken")

	became := func(id string) string {
		_, state := w.fold()
		return Became(state, state.Items[id])
	}
	for id, want := range map[string][2]string{
		"req_1": {"taken", "sto_1 takes it up: agreed; sto_1 is at inbox"},
		"req_5": {"used", "sto_1 takes it up: agreed; sto_1 is at inbox"},
		"req_3": {"dropped", "was declined: it costs too much"},
		"req_4": {"read", "waits for somebody with the right manage to take it up or decline it"},
	} {
		if it := w.item(id); it.Step != want[0] || it.Ended != (id != "req_4") || became(id) != want[1] {
			t.Errorf("%s is at %s, ended %t: %q", id, it.Step, it.Ended, became(id))
		}
	}
	w.must(w.book.Move("sto_1", "burnt", "", "the lamp is out", ann))
	if want := "sto_1 takes it up: agreed; sto_1 ended at burnt: the lamp is out"; became("req_1") != want {
		t.Errorf("req_1 %q, and not %q", became("req_1"), want)
	}
	_, state := w.fold()
	var open []string
	for _, it := range AboutProcess(state) {
		open = append(open, it.ID)
	}
	if !slices.Equal(open, []string{"req_4"}) {
		t.Errorf("%v are open", open)
	}
}

func TestASettingThatLeavesNoWayToAskIsRefused(t *testing.T) {
	t.Parallel()
	for want, change := range map[string]func(*Set){
		"manage needs roles that are described":                     func(s *Set) { s.Roles = nil },
		"orchestrator only says something beside manage = true":     func(s *Set) { ungoverned(s); lets(s) },
		"nobody else could ask for a change":                        func(s *Set) { s.Requests = nil },
		"unless requests has workflow, taken and declined":          func(s *Set) { s.Requests.Taken, s.Requests.Declined = "", "" },
		"requests may not come to workflow change too":              func(s *Set) { s.Requests = &Requests{Workflow: "change", Taken: "sent", Declined: "burnt"} },
		"requests: taken and declined go together":                  func(s *Set) { s.Requests.Declined = "" },
		"requests: taken and declined both name step taken":         func(s *Set) { s.Requests.Declined = "taken" },
		`requests: "read" is not an end of workflow wish`:           func(s *Set) { s.Requests.Taken = "read" },
		"which need manage = true beside the workflow that applies": func(s *Set) { s.Applies.Manage = false },
	} {
		if _, err := Check(governed(t, "one", change)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v does not hold %q", err, want)
		}
	}
}
