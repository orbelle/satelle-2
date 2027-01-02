package engine

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const nobodyNow = "no route from process was open to anybody"

var guest = Actor{Name: "guest", Kind: ledger.KindPerson, Roles: []string{Orchestrator}}

func parking() *Set {
	return &Set{Source: "aaa", Rules: Rules{Default: "job"},
		Workflows: map[string]Workflow{"job": {Name: "job", Start: "intake",
			Steps: map[string]Step{
				"intake":  {Gates: [][]string{{"shape"}}, Pass: "ready"},
				"ready":   {Gates: [][]string{{"sign"}}, Pass: "done"},
				"process": {Park: true},
				"done":    {End: true},
				"dropped": {End: true},
				"closed":  {End: true},
			},
			Routes: []Route{
				{From: []string{"intake"}, To: "process"},
				{From: []string{"process"}, To: "ready", By: []string{"admin"}},
				{From: []string{"process", "ready"}, To: "dropped", By: []string{"admin"}},
				{From: []string{"process"}, To: "closed", By: []string{"admin"}, Gates: [][]string{{"leave"}}},
			}}},
		Gates: map[string]Gate{"shape": {Command: "look"}, "sign": {Person: "admin"}, "leave": {Command: "ask"}},
		Trial: &Trials{Ends: []string{"ready"}},
		Roles: map[string][]string{"admin": rights},
		People: map[string][]string{
			"ann": {"admin"},
		},
	}
}

func withoutAdmin(change func(*Set)) *Set {
	set := parking()
	set.Source = "bbb"
	flow := set.Workflows["job"]
	delete(flow.Steps, "process")
	flow.Routes = []Route{{From: []string{Any}, To: "dropped"}}
	set.Workflows["job"] = flow
	set.Gates["sign"] = Gate{Command: "look"}
	set.Roles = map[string][]string{"lead": {RightManage, RightAnswer}, "maker": {RightChange}}
	set.People = map[string][]string{"ann": {"lead"}, "bo": {"maker"}}
	if change != nil {
		change(set)
	}
	return set
}

func (w *world) jobs(ids ...string) {
	w.t.Helper()
	for _, id := range ids {
		w.must(w.book.Create(id, Created{Revision: Revision{ID: "one"}}, w.person("ann")))
	}
}

func (w *world) parks(ids ...string) {
	w.t.Helper()
	w.jobs(ids...)
	for _, id := range ids {
		w.must(w.book.Move(id, "process", "", "the process is at fault", w.person("ann")))
	}
}

func (w *world) waitsForAdmin(id string) {
	w.t.Helper()
	w.jobs(id)
	w.end(w.startsGate(id, "shape"), Passed)
	w.does(KindMove, id)
	w.does(KindPerson, id)
}

func TestAStuckItemIsEndedByWhoeverMayAnswerOnceTheGatesOfItsRoutePass(t *testing.T) {
	t.Parallel()
	w := newWorld(t, parking())
	w.parks("sto_1", "sto_2")
	w.waitsForAdmin("sto_3")
	w.applies(withoutAdmin(nil))
	ann := w.person("ann")
	ended := func(id, to, reason, note string) {
		t.Helper()
		by, a := w.last(id, OpMoved)
		if it := w.item(id); !it.Ended || it.Step != to {
			t.Errorf("%s is at %s", id, it.Step)
		}
		if a.By != "ann" || a.Reason != reason+"; "+note || !a.Unstuck || by != "ann" && by != satelle.Name {
			t.Errorf("%s recorded %+v", by, a)
		}
	}

	w.refused(w.book.Move("sto_1", "dropped", "", " ", ann), "needs a reason")
	w.must(w.book.Move("sto_1", "dropped", "", "nobody wants it", ann))
	ended("sto_1", "dropped", "nobody wants it", nobodyNow)
	if role := roleOf(t, w.store); role != "lead" {
		t.Errorf("the ledger names the role %q", role)
	}

	for _, says := range []Verdict{Failed, Passed} {
		w.must(w.book.Move("sto_2", "closed", "", "it is done elsewhere", ann))
		w.at("sto_2", "process")
		w.end(w.startsGate("sto_2", "leave"), says)
		if says == Failed {
			w.does(KindDecline, "sto_2")
			w.at("sto_2", "process")
		}
	}
	w.does(KindMove, "sto_2")
	ended("sto_2", "closed", "it is done elsewhere", nobodyNow)

	w.must(w.book.Move("sto_3", "dropped", "", "nobody can sign it", ann))
	ended("sto_3", "dropped", "nobody can sign it", "no route from ready was open to anybody")
}

func TestAStuckItemIsTakenOnUnderTheAppliedVersionWithoutPassingOverAGate(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*Set){
		"its step is gone":        nil,
		"its step is still there": func(set *Set) { set.Workflows["job"].Steps["process"] = Step{Park: true} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			first, second := parking(), withoutAdmin(change)
			first.Gates["leave"] = Gate{Person: "admin"}
			w := newWorld(t, first)
			w.parks("sto_1", "sto_2", "sto_4")
			w.waitsForAdmin("sto_3")
			w.jobs("sto_5")
			w.end(w.startsGate("sto_5", "shape"), Passed)
			w.must(w.book.Move("sto_5", "process", "", "wait", w.person("ann")))
			w.must(w.book.Move("sto_4", "closed", "", "no", w.person("ann")))
			w.does(KindPerson, "sto_4")
			w.applies(second)
			ann := w.person("ann")
			for id, to := range map[string]string{"sto_1": "intake", "sto_3": "ready", "sto_4": "intake", "sto_5": "ready"} {
				was := w.item(id).Step
				w.refused(w.book.Adopt(id, to, "", ann), "needs a reason")
				w.must(w.book.Adopt(id, to, "the process is mended", ann))
				by, a := w.last(id, OpAdopted)
				if by != "ann" || a.Reason != "the process is mended; no route from "+was+" was open to anybody" || !a.Unstuck ||
					a.Version != first.Version() || a.Onto != second.Version() || a.Source != "aaa" || a.Commit != "bbb" {
					t.Errorf("%s recorded %+v", by, a)
				}
				if it := w.item(id); it.Step != to || it.Version != second.Version() || it.Request != nil || it.Prior != "" {
					t.Errorf("%s is at %s under %s, set aside from %q", id, it.Step, it.Version, it.Prior)
				}
			}
			w.refused(w.book.Adopt("sto_2", "ready", "go on", ann), "gate shape of step intake has not passed")
			w.refused(w.book.Adopt("sto_2", "elsewhere", "go on", ann), "the applied workflow has no step elsewhere")
			w.at("sto_2", "process")
		})
	}
}

func TestAStuckItemIsNotTakenOnPastTheGateOfARoute(t *testing.T) {
	t.Parallel()
	w := newWorld(t, parking())
	w.parks("sto_1")
	w.applies(withoutAdmin(func(set *Set) {
		flow := set.Workflows["job"]
		flow.Steps["intake"] = Step{}
		flow.Routes = append(flow.Routes, Route{From: []string{"intake"}, To: "ready", Gates: [][]string{{"leave"}}})
		set.Workflows["job"] = flow
	}))
	w.refused(w.book.Adopt("sto_1", "ready", "go on", w.person("ann")), "only a route leads there whose gates have not passed")
	w.must(w.book.Adopt("sto_1", "intake", "go on", w.person("ann")))
}

func TestAnItemWithARouteOpenToSomebodyIsMovedAndAdoptedAsBefore(t *testing.T) {
	t.Parallel()
	const helps = "is open to anybody"
	for name, c := range map[string]struct {
		by    []string
		when  When
		stuck bool
	}{
		"everybody":                  {},
		"the orchestrator":           {by: []string{Orchestrator}},
		"satelle":                    {by: []string{"satelle"}},
		"a person":                   {by: []string{"admin", "bo"}},
		"a role that somebody has":   {by: []string{"maker"}},
		"a role that a member has":   {by: []string{"visitor"}},
		"a condition that fails":     {when: When{Tag: "rain"}, stuck: true},
		"somebody who was taken out": {by: []string{"eve"}, stuck: true},
		"a role of nobody else":      {by: []string{"gone"}, stuck: true},
		"a service":                  {by: []string{"robot", "monitor"}, stuck: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			first := parking()
			first.Workflows["job"].Routes[1].By, first.Workflows["job"].Routes[1].When = c.by, c.when
			w := newWorld(t, first)
			w.parks("sto_1")
			w.applies(withoutAdmin(func(set *Set) {
				set.Roles["visitor"], set.Roles["gone"], set.Roles["robot"] = []string{RightAsk}, []string{RightAsk}, []string{RightAsk}
				set.People["eve"] = []string{"gone"}
			}))
			ann := w.person("ann")
			for _, m := range []staff.Membership{{Who: "di", Role: "visitor"}, {Who: "monitor", Role: "robot", Service: true}} {
				w.must(w.book.Member(staff.Joined, m, ann))
			}
			w.must(w.book.Member(staff.Left, staff.Membership{Who: "eve"}, ann))
			by := ann
			if !c.stuck {
				by = w.person("bo")
			}
			moved, adopted := w.book.Move("sto_1", "dropped", "", "no", by), error(nil)
			if c.stuck {
				w.must(moved)
				return
			}
			adopted = w.book.Adopt("sto_1", "intake", "go on", by)
			w.refused(moved, "the route from process to dropped is for admin, and bo is not one")
			w.refused(adopted, "is set aside at process, and leaves it only by a route")
			if strings.Contains(moved.Error()+adopted.Error(), helps) {
				t.Errorf("it is taken for stuck: %v; %v", moved, adopted)
			}
		})
	}

	w := newWorld(t, parking())
	w.must(w.book.Try("try_1", Created{}, withoutAdmin(func(set *Set) {
		set.Workflows["job"].Steps["process"] = Step{Park: true}
		flow := set.Workflows["job"]
		flow.Routes = parking().Workflows["job"].Routes
		set.Workflows["job"] = flow
	}), w.person("ann")))
	w.must(w.book.Move("try_1", "process", "", "wait", w.person("ann")))
	w.applies(withoutAdmin(nil))
	moved := w.book.Move("try_1", "dropped", "", "no", w.person("bo"))
	w.refused(moved, "is for admin, and bo is not one")
	if strings.Contains(moved.Error(), helps) {
		t.Errorf("a trial is taken for stuck: %v", moved)
	}
}

func TestOnlyAPersonWhoMayAnswerUnsticksAnItemAndARefusalNamesTheCommands(t *testing.T) {
	t.Parallel()
	const ends = "satelle move sto_1 dropped REASON, or satelle move sto_1 closed REASON"
	const takes = "satelle move sto_1 STEP --adopt REASON, where STEP is intake"
	admin := Actor{Name: "admin", Kind: ledger.KindPerson, Roles: []string{Orchestrator}}
	refuses := func(w *world, by Actor, why string, commands ...string) {
		t.Helper()
		for _, err := range []error{w.book.Move("sto_1", "dropped", "", "no", by), w.book.Adopt("sto_1", "intake", "go on", by)} {
			w.refused(err, why)
			for _, command := range []string{ends, takes} {
				if strings.Contains(err.Error(), command) != slices.Contains(commands, command) {
					t.Errorf("%s is told: %v", by.Name, err)
				}
			}
		}
	}
	for _, described := range []bool{true, false} {
		w := newWorld(t, parking())
		w.parks("sto_1", "sto_2", "sto_3")
		w.applies(withoutAdmin(func(set *Set) {
			if !described {
				set.Roles = nil
			}
		}))
		agents := []Actor{orchestrator, Client("claude", "ann"), {Name: "coder", Kind: ledger.KindAgent}, guest, admin}
		for _, by := range agents {
			refuses(w, by, "only by a person of this factory with the right answer, and "+by.Name+" is not one", ends, takes)
		}
		by := w.person("bo")
		if described {
			refuses(w, by, "this needs the right answer", ends, takes)
			by = w.person("ann")
		}
		w.refused(w.book.Move("sto_1", "ready", "", "go on", by), "is for admin, and "+by.Name+" is not one; no route from process is open to anybody, so a person with the right answer can use "+ends+", or "+takes)
		w.must(w.book.Pause("sto_1", "", time.Time{}, "not now", w.person("bo")))
		for _, err := range []error{w.book.Move("sto_1", "ready", "", "go on", by), w.book.Adopt("sto_1", "intake", "go on", by)} {
			w.refused(err, "take it off first; no route from process is open to anybody, so a person with the right answer can use "+ends+", or "+takes)
		}
		w.must(w.book.Pause("sto_3", "", time.Time{}, "not now", w.person("bo")))
		w.must(w.book.Move("sto_3", "dropped", "", "no", by))
		w.at("sto_3", "dropped")
		w.must(w.book.Unpause("sto_1", "", w.person("bo")))
		w.must(w.book.Move("sto_1", "closed", "", "no", by))
		refuses(w, by, "is already being judged")
		w.must(w.book.Adopt("sto_2", "intake", "go on", by))
		w.at("sto_2", "intake")
	}

	set := parking()
	set.Workflows["job"].Routes[1].By, set.Workflows["job"].Routes[2].By, set.Workflows["job"].Routes[3].By = []string{"nobody"}, []string{"nobody"}, []string{"nobody"}
	w := newWorld(t, set)
	w.parks("sto_1")
	err := w.book.Adopt("sto_1", "intake", "go on", w.person("ann"))
	w.refused(err, "already on the applied workflow; ")
	if !strings.HasSuffix(err.Error(), ends) {
		t.Errorf("it is told: %v", err)
	}

	set = parking()
	flow := set.Workflows["job"]
	flow.Routes = flow.Routes[:2]
	set.Workflows["job"] = flow
	w = newWorld(t, set)
	w.parks("sto_1")
	w.applies(withoutAdmin(nil))
	refuses(w, guest, "guest is not one", takes)
}

func TestAnApplyNamesEachItemThatItLeavesStuckAndNoOther(t *testing.T) {
	t.Parallel()
	first := parking()
	flow := first.Workflows["job"]
	flow.Steps["yard"], flow.Steps["cellar"] = Step{Park: true}, Step{Park: true}
	flow.Routes = append(flow.Routes,
		Route{From: []string{"intake"}, To: "yard"},
		Route{From: []string{"intake"}, To: "cellar"},
		Route{From: []string{"yard"}, To: "dropped", By: []string{"admin", "maker"}},
		Route{From: []string{"cellar"}, To: "dropped", By: []string{"nobody"}})
	first.Workflows["job"] = flow
	w := newWorld(t, first)
	ann := w.person("ann")
	w.parks("sto_parked", "sto_judged", "sto_ended")
	w.must(w.book.Move("sto_judged", "closed", "", "it is done elsewhere", ann))
	w.startsGate("sto_judged", "leave")
	w.must(w.book.Move("sto_ended", "dropped", "", "no", ann))
	w.waitsForAdmin("sto_signed")
	w.jobs("sto_shared", "sto_before", "sto_working")
	w.must(w.book.Move("sto_shared", "yard", "", "wait", ann))
	w.must(w.book.Move("sto_before", "cellar", "", "wait", ann))
	w.startsGate("sto_working", "shape")
	w.must(w.book.Try("try_1", Created{}, parking(), ann))
	w.must(w.book.Move("try_1", "process", "", "wait", ann))

	got, err := w.book.Apply(withoutAdmin(nil), owner)
	w.must(err)
	const opens = " is open to anybody, so a person with the right answer can use satelle move "
	want := []string{
		"sto_parked is stuck at process, which waits for admin: no route from process" + opens + "sto_parked dropped REASON, " +
			"or satelle move sto_parked closed REASON, or satelle move sto_parked STEP --adopt REASON, where STEP is intake",
		"sto_judged is stuck at process, which waits for admin: its move to closed is being judged, and if that does not pass: no route from process" + opens + "sto_judged dropped REASON, " +
			"or satelle move sto_judged closed REASON, or satelle move sto_judged STEP --adopt REASON, where STEP is intake",
		"sto_signed is stuck at ready, which waits for admin: no route from ready" + opens + "sto_signed dropped REASON, " +
			"or satelle move sto_signed STEP --adopt REASON, where STEP is intake or ready",
	}
	if !slices.Equal(got, want) {
		t.Errorf("the apply names\n%s\nand not\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	got, err = w.book.Apply(withoutAdmin(func(set *Set) { set.Source = "ccc" }), owner)
	w.must(err)
	if len(got) != 0 {
		t.Errorf("the next apply names what was stuck before it: %q", got)
	}
}

func TestAnItemThatNoCommandCanHelpIsNamedWithWhoOpensItsWay(t *testing.T) {
	t.Parallel()
	first := parking()
	flow := first.Workflows["job"]
	flow.Routes = flow.Routes[:2]
	first.Workflows["job"] = flow
	w := newWorld(t, first)
	w.parks("sto_1")
	got, err := w.book.Apply(withoutAdmin(func(set *Set) {
		other := set.Workflows["job"]
		other.Name = "other"
		set.Workflows, set.Rules.Default = map[string]Workflow{"other": other}, "other"
	}), owner)
	w.must(err)
	want := "sto_1 is stuck at process, which waits for admin: satelle move can neither end it nor take it on now, and it can go on once a commit is applied whose people hold admin"
	if !slices.Equal(got, []string{want}) {
		t.Errorf("the apply names %q", got)
	}
	again := parking()
	again.Source = "ccc"
	w.applies(again)
	w.must(w.book.Move("sto_1", "ready", "", "go on", w.person("ann")))
	w.at("sto_1", "ready")
}
