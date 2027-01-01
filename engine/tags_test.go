package engine

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func (w *world) sung(id string) {
	w.t.Helper()
	w.must(w.book.Create(id, Created{Tags: []string{"old"}, Revision: Revision{ID: id}}, owner))
	for !w.item(id).Ended {
		due, err := w.book.Due()
		w.must(err)
		i := slices.IndexFunc(due, func(a Action) bool {
			return a.Item == id && (a.begins() || a.Kind == KindSkip || a.Kind == KindMove)
		})
		if i < 0 {
			w.t.Fatalf("nothing of %s is due: %+v", id, due)
		}
		w.must(w.book.Do(due[i], satelle, "host-1"))
		if due[i].begins() {
			w.end(due[i], Passed)
		}
	}
}

func untagged(it Item) Item {
	it.Tags, it.Tagged = nil, 0
	return it
}

func TestTagsChangeOnOpenAndEndedStoriesAndNothingElseDoes(t *testing.T) {
	t.Parallel()
	w := judged(t)
	w.sung("sto_2")
	w.must(w.book.Reword("sto_1", Created{Tags: []string{"old", "kept"}}, owner))
	w.end(w.begin("metre", 0), Passed)
	w.begin("pair", 0)
	ids := []string{"sto_1", "sto_2"}
	before := map[string]Item{}
	for _, id := range ids {
		before[id] = w.item(id)
	}
	standing := w.book.Standing("sto_1")
	due, err := w.book.Due()
	w.must(err)
	n := len(w.store.events)

	_, err = w.book.Tag([]string{"sto_1", "sto_9"}, []string{"epic:web"}, nil, "", orchestrator)
	w.refused(err, "there is no item sto_9")
	_, err = w.book.Tag([]string{"sto_1", "sto_1"}, []string{"epic:web"}, nil, "", orchestrator)
	w.refused(err, "sto_1 is named twice")
	if len(w.store.events) != n {
		t.Fatal("a call that is refused changed a story")
	}
	changed, err := w.book.Tag(ids, []string{"epic:web", "epic:web"}, []string{"old"}, "", orchestrator)
	w.must(err)
	if !slices.Equal(changed, ids) || len(w.store.events) != n+2 {
		t.Fatalf("it changed %v with %d events", changed, len(w.store.events)-n)
	}
	for i, id := range ids {
		if e := w.store.events[n+i]; e.Operation != OpTagged || e.Subject != id || e.Actor != orchestrator.Name || e.ActorKind != orchestrator.Kind {
			t.Errorf("the event is %+v", e)
		}
		now := w.item(id)
		if want := map[string][]string{"sto_1": {"kept", "epic:web"}, "sto_2": {"epic:web"}}[id]; !slices.Equal(now.Tags, want) {
			t.Errorf("%s has the tags %v, and not %v", id, now.Tags, want)
		}
		if !reflect.DeepEqual(untagged(now), untagged(before[id])) {
			t.Errorf("more than the tags of %s changed: from\n%+v\nto\n%+v", id, before[id], now)
		}
	}
	if now := w.book.Standing("sto_1"); !slices.Equal(now, standing) {
		t.Errorf("the gates stand as %+v, and before as %+v", now, standing)
	}
	if now, err := w.book.Due(); err != nil || !reflect.DeepEqual(now, due) {
		t.Errorf("due is %+v, and before %+v: %v", now, due, err)
	}
	if changed, err := w.book.Tag(ids, []string{"epic:web"}, []string{"old"}, "", orchestrator); err != nil || len(changed) != 0 || len(w.store.events) != n+2 {
		t.Errorf("the same again changed %v with %d events: %v", changed, len(w.store.events)-n-2, err)
	}
}

func TestATagThatTheProcessActsOnIsRefusedWithWhatNamesIt(t *testing.T) {
	t.Parallel()
	w := judged(t)
	w.sung("sto_2")
	_, err := w.book.Apply(&Set{
		Workflows: map[string]Workflow{"song": {Name: "song", Start: "verse", Steps: map[string]Step{
			"verse":  {Gates: [][]string{{"tune"}}, Pass: "chorus", Fail: "verse"},
			"chorus": {Gates: [][]string{{"wet"}}, Pass: "sung", Fail: "verse", When: When{Tag: "choir"}},
			"sung":   {End: true},
			"binned": {End: true},
		}, Routes: []Route{{From: []string{Any}, To: "binned", When: When{Tag: "bad"}}}}},
		Gates:   map[string]Gate{"tune": {Command: "hum"}, "wet": {Command: "soak", When: When{Tag: "storm"}}},
		Rules:   Rules{Default: "song", Rule: []Rule{{Tag: "ballad", Workflow: "song"}}},
		Depends: Depends{Tag: "after", MetBy: []string{"sung"}},
		Waiting: &Waiting{Min: 1, Max: 5, Last: Duration(time.Hour), Window: Duration(time.Hour), Tags: []string{"urgent"}},
	}, owner)
	w.must(err)
	for tag, c := range map[string]struct {
		names  string
		brings bool
	}{
		"after:sto_1": {"depends", false},
		"ballad":      {"workflows.rule", false},
		"urgent":      {"waiting.tags", false},
		"bad":         {"the route to binned of workflow song", false},
		"choir":       {"step chorus of workflow song", true},
		"storm":       {"gate wet", true},
	} {
		for _, id := range []string{"sto_1", "sto_2"} {
			reason, add := "it matters", "because "+c.names+" names it: satelle story revise changes it"
			remove := add
			if c.brings && id == "sto_1" {
				reason, add = "", "needs a reason, because "+c.names+" names it"
				remove = "because " + c.names + " names it: only a person of the factory takes it away, with satelle story revise"
			}
			_, err := w.book.Tag([]string{id}, []string{tag}, nil, reason, orchestrator)
			w.refused(err, add)
			_, err = w.book.Tag([]string{id}, nil, []string{tag}, "it matters", orchestrator)
			w.refused(err, remove)
		}
	}
	_, err = w.book.Tag([]string{"sto_2", "sto_1"}, []string{"rain"}, nil, "", orchestrator)
	w.refused(err, "tag rain of sto_1 needs a reason, because gate wet names it")
	if one, two := w.item("sto_1"), w.item("sto_2"); len(one.Tags) != 0 || !slices.Equal(two.Tags, []string{"old"}) {
		t.Errorf("what was refused gave the tags %v and %v", one.Tags, two.Tags)
	}
	for _, tag := range []string{"", "two words", "a\ttab"} {
		_, err = w.book.Tag([]string{"sto_1"}, []string{tag}, nil, "", orchestrator)
		w.refused(err, "is no tag to add")
	}
	_, err = w.book.Tag([]string{"sto_1"}, []string{"epic:web"}, []string{"epic:web"}, "", orchestrator)
	w.refused(err, "tag epic:web is both added and removed")
	for id, tag := range map[string]string{"sto_1": "after", "sto_2": "rain"} {
		if changed, err := w.book.Tag([]string{id}, []string{tag}, nil, "", orchestrator); err != nil || !slices.Equal(changed, []string{id}) {
			t.Errorf("tag %s of %s, which nothing names: %v %v", tag, id, changed, err)
		}
	}
}

func TestOnlyAPersonOfTheFactoryOrTheOrchestratorTagsAStory(t *testing.T) {
	t.Parallel()
	w := judged(t)
	_, err := w.book.Tag([]string{"sto_1"}, []string{"epic:web"}, nil, "", bystander)
	w.refused(err, "bo is neither")
	_, err = w.book.Tag([]string{"sto_1"}, []string{"epic:web"}, nil, "", orchestrator)
	w.must(err)
}

var operator = Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{"owner", Orchestrator}}

func (w *world) reported(id, gate string) (results []Result) {
	w.t.Helper()
	for _, e := range w.store.events {
		if e.Subject == id && (e.Operation == OpFinished || e.Operation == OpAsked) {
			w.must(with(e, func(r Result) {
				if r.Gate == gate {
					results = append(results, r)
				}
			}))
		}
	}
	return results
}

func (w *world) taggings(id string) (all []tagged) {
	w.t.Helper()
	for _, e := range w.store.events {
		if e.Subject == id && e.Operation == OpTagged {
			w.must(with(e, func(v tagged) { all = append(all, v) }))
		}
	}
	return all
}

func TestAnAgentAddsOnlyTheTagsThatItsStepOrGateLists(t *testing.T) {
	t.Parallel()
	const key = "adds_tags = [\"big\", \"loud\"]\n"
	for name, c := range map[string]struct{ keys, unlisted string }{
		"with the key":    {key, `tag "wild" is not added`},
		"without the key": {"", `tag "big" is not added`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, loaded(t, lookedAt(t, "delivery.toml", "agent = \"planner\"\n", "agent = \"planner\"\n"+c.keys,
				"factory.toml", "review = \"plan-review\"\n", "review = \"plan-review\"\n"+c.keys,
				"factory.toml", "review = \"still-wanted\"\n", "review = \"still-wanted\"\n"+c.keys)))
			named := []Tagging{{"big", "it grew"}, {"wild", "why not"}, {"loud", " "}, {"big", "it grew again"}}
			for _, one := range []struct{ id, gate, agent string }{{"sto_1", "", "planner"}, {"sto_2", "plan-review", "reviewer"}, {"sto_3", "still-wanted", "reviewer"}} {
				if one.gate == "still-wanted" {
					w.waiting(one.id)
					w.pass(10 * day)
					w.says(Report{Answer: "keep", Reason: "it is fine", Tags: named})
				} else {
					w.reports[map[string]string{"": "plan"}[one.gate]+one.gate] = []Report{{Verdict: Passed, Reason: "it is fine", Tags: named}}
					w.create(one.id, Created{})
				}
				w.settle()
				r := w.reported(one.id, one.gate)[0]
				if r.Verdict != Passed || !strings.HasPrefix(r.Reason, "it is fine; ") || !strings.Contains(r.Reason, c.unlisted) || !strings.Contains(r.Reason, `tag "loud" is not added`) || len(r.Tags) != 0 {
					t.Errorf("%s: the result is %+v", one.id, r)
				}
				var want []tagged
				if c.keys != "" {
					want = []tagged{{Added: []string{"big"}, Gate: one.gate, Agent: one.agent, Reason: "added big: it grew"}}
				}
				if got := w.taggings(one.id); !reflect.DeepEqual(got, want) || slices.Contains(w.item(one.id).Tags, "big") != (c.keys != "") {
					t.Errorf("%s: the records are %+v, and it has the tags %v", one.id, got, w.item(one.id).Tags)
				}
			}
		})
	}
}

func TestTheTagsOfAResultAreThereWhateverItsVerdictIs(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*Result){
		"passed":    func(r *Result) { r.Verdict = Passed },
		"failed":    func(r *Result) { r.Verdict = Failed },
		"cannot":    func(r *Result) { r.Verdict = Cannot },
		"an action": func(r *Result) { r.Verdict, r.Call = "", toDo() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, manned(loaded(t, edited(t, "delivery.toml", "agent = \"planner\"\n", "agent = \"planner\"\nadds_tags = [\"risk:high\"]\n"))))
			w.create("sto_1", Created{})
			w.settleTo("sto_1", KindAgent)
			a := w.due(KindAgent, "sto_1")[0]
			w.must(w.book.Do(a, satelle, "host-1"))
			r := a.Answer(Passed, "I looked")
			end(&r)
			r.Tags = []Tagging{{"risk:high", "it opens a port"}}
			calls := w.store.calls
			w.must(w.book.Finish(r, satelle))
			if it := w.item("sto_1"); !slices.Equal(it.Tags, []string{"risk:high"}) || w.store.calls != calls+1 || len(w.taggings("sto_1")) != 1 {
				t.Errorf("after %d appends it has the tags %v: %s", w.store.calls-calls, it.Tags, w.history("sto_1"))
			}
		})
	}
}

func TestATagOfAWhenIsAddedToAnOpenStoryWithAReason(t *testing.T) {
	t.Parallel()
	for _, by := range []Actor{operator, orchestrator} {
		w := judged(t)
		w.sung("sto_2")
		n := len(w.store.events)
		for _, reason := range []string{"", " \n"} {
			_, err := w.book.Tag([]string{"sto_1"}, []string{"rain"}, nil, reason, by)
			w.refused(err, "tag rain of sto_1 needs a reason, because gate wet names it")
		}
		_, err := w.book.Tag([]string{"sto_1"}, []string{"rain"}, nil, "it is outside", bystander)
		w.refused(err, "bo is neither")
		_, err = w.book.Tag([]string{"sto_2"}, []string{"rain"}, nil, "it is outside", by)
		w.refused(err, "because gate wet names it")
		if len(w.store.events) != n {
			t.Fatal("what was refused is recorded")
		}
		_, err = w.book.Tag([]string{"sto_1"}, []string{"rain"}, nil, "it is outside", by)
		w.must(err)
		if got := w.taggings("sto_1"); len(got) != 1 || got[0].Reason != "added rain: it is outside" || !slices.Equal(w.item("sto_1").Tags, []string{"rain"}) {
			t.Errorf("%s: the records are %+v", by.Name, got)
		}
	}
}

func TestAnAddedTagCountsForWhatIsStillToCome(t *testing.T) {
	t.Parallel()
	for _, at := range []string{"verse", "bridge"} {
		t.Run(at, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, &Set{
				Workflows: map[string]Workflow{"song": {Name: "song", Start: "verse", Steps: map[string]Step{
					"verse":  {Gates: [][]string{{"metre", "wet"}}, Pass: "bridge", Fail: "verse"},
					"bridge": {Needs: []string{"wet"}, Command: "play", Pass: "encore", Fail: "verse"},
					"encore": {When: When{Tag: "rain"}, Command: "again", Pass: "sung", Fail: "verse"},
					"sung":   {End: true},
				}}},
				Gates: map[string]Gate{"metre": {Command: "count"}, "wet": {Command: "soak", When: When{Tag: "rain"}}},
				Rules: Rules{Default: "song"},
			})
			w.must(w.book.Create("sto_1", Created{Revision: Revision{ID: "one"}}, owner))
			next := func() Action {
				t.Helper()
				due, err := w.book.Due()
				w.must(err)
				i := slices.IndexFunc(due, func(a Action) bool { return a.Kind != KindWait })
				if i < 0 {
					t.Fatalf("nothing is due: %+v", due)
				}
				return due[i]
			}
			does := func(a Action) {
				t.Helper()
				w.must(w.book.Do(a, satelle, "host-1"))
				if a.begins() {
					w.end(a, Passed)
				}
			}
			for w.item("sto_1").Step != at || len(w.item("sto_1").Results) != 2 {
				does(next())
			}
			before := w.item("sto_1")
			if before.Results["wet#0"].Verdict != Skipped || before.Results["metre#0"].Verdict != Passed {
				t.Fatalf("the gates stand as %+v", before.Results)
			}
			_, err := w.book.Tag([]string{"sto_1"}, []string{"rain"}, nil, "it is outside", orchestrator)
			w.must(err)
			if now := w.item("sto_1"); !reflect.DeepEqual(untagged(now), untagged(before)) {
				t.Errorf("more than the tags changed: from\n%+v\nto\n%+v", before, now)
			}
			if a := next(); a.Gate != "wet" || !a.begins() || a.Step != at || a.Revision.ID != "one" {
				t.Errorf("after the tag this is due: %+v", a)
			}
			var worked []string
			for !w.item("sto_1").Ended {
				a := next()
				if a.Kind == KindSkip || a.Cause == CauseSkip {
					t.Errorf("it is still skipped: %+v", a)
				}
				if a.begins() {
					worked = append(worked, a.Step+"/"+a.Gate)
				}
				does(a)
			}
			if want := []string{at + "/wet", "bridge/", "encore/"}; !slices.Equal(worked, want) {
				t.Errorf("it did %v, and not %v", worked, want)
			}
			if got := w.breaches("sto_1", w.store.events); len(got) != 0 {
				t.Errorf("the finished story has breaches: %+v", got)
			}
		})
	}
}

func TestOnlyAPersonTakesAwayATagThatBringsAStepOrAGate(t *testing.T) {
	t.Parallel()
	version := func(gate, step string) *Set {
		return &Set{
			Workflows: map[string]Workflow{"song": {Name: "song", Start: "verse", Steps: map[string]Step{
				"verse":  {Gates: [][]string{{"wet"}}, Pass: "chorus", Fail: "verse"},
				"chorus": {Command: "hum", Pass: "sung", Fail: "verse", When: When{Tag: step}},
				"sung":   {End: true},
			}}},
			Gates: map[string]Gate{"wet": {Command: "soak", When: When{Tag: gate}}},
			Rules: Rules{Default: "song"},
		}
	}
	for name, c := range map[string]struct {
		later      *Set
		tag, names string
	}{
		"in the one version":            {nil, "rain", "gate wet"},
		"a gate of the version applied": {version("storm", "duet"), "storm", "gate wet"},
		"a step of the version applied": {version("rain", "choir"), "choir", "step chorus of workflow song"},
		"only in the version it is on":  {version("storm", "duet"), "rain", "gate wet"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, version("rain", "duet"))
			first := w.set().Version()
			w.must(w.book.Create("sto_1", Created{Title: "one", Tags: []string{c.tag, "free"}, Repository: "child", Revision: Revision{ID: "one"}}, owner))
			if c.later != nil {
				_, err := w.book.Apply(c.later, owner)
				w.must(err)
			}
			if it := w.item("sto_1"); it.Version != first || (w.set().Version() == first) != (c.later == nil) {
				t.Fatalf("it is on version %s, and %s is applied", it.Version, w.set().Version())
			}
			without, elsewhere := Created{Title: "two", Repository: "child"}, Created{Title: "two", Repository: "site"}
			only := "tag " + c.tag + " of sto_1 is taken away only by a person of the factory, because " + c.names + " names it"
			said := func() uint64 { it := w.item("sto_1"); return it.Said() }
			for _, by := range []Actor{orchestrator, Client("claude", "ann"), satelle} {
				w.refused(w.book.Reword("sto_1", without, by), only)
				w.refused(w.book.Reword("sto_1", elsewhere, by), only)
				w.refused(w.book.RewordSince("sto_1", said(), without, by), only)
				w.must(w.book.Reword("sto_1", Created{Title: "kept by " + by.Name, Repository: "child", Tags: []string{c.tag}}, by))
			}
			for _, by := range []Actor{operator, orchestrator} {
				_, err := w.book.Tag([]string{"sto_1"}, nil, []string{c.tag}, "it is dry", by)
				w.refused(err, "with satelle story revise")
			}
			w.must(w.book.RewordSince("sto_1", said(), without, operator))
			if it := w.item("sto_1"); len(it.Tags) != 0 {
				t.Errorf("a person left the tags %v", it.Tags)
			}
			w.must(w.book.Reword("sto_1", Created{Title: "two", Repository: "child", Tags: []string{c.tag}}, orchestrator))
			w.must(w.book.Reword("sto_1", without, operator))
			if it := w.item("sto_1"); len(it.Tags) != 0 {
				t.Errorf("a person left the tags %v", it.Tags)
			}
		})
	}
}
