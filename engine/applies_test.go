package engine

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func ruled(t *testing.T, source string, changes ...string) *Set {
	t.Helper()
	set := loaded(t, edited(t, changes...))
	set.Source = source
	set.People = map[string][]string{"ann": {"owner"}, "bo": nil}
	set.Repositories = []string{"child", "factory"}
	set.Applies = &Applies{Workflow: "substrate", By: []string{"owner"}, Repository: "factory", Branch: "main"}
	return set
}

func (w *world) appliedFirst(set *Set) {
	w.t.Helper()
	_, err := w.book.Bring(set, Brought{As: AsFirst, Reason: "a new factory"}, "", owner)
	w.must(err)
}

func (w *world) brings(set *Set, how Brought, by Actor) error {
	w.t.Helper()
	_, err := w.book.Bring(set, how, w.book.f.applied.Current, by)
	return err
}

func (w *world) applying(id string) Brought {
	w.t.Helper()
	w.create(id, Created{Category: "substrate", Repository: "factory"})
	return w.underWay(id)
}

func (w *world) underWay(id string) Brought {
	w.t.Helper()
	w.must(w.book.Revise(id, Revision{ID: "rev-" + id, Base: "aaa"}, satelle))
	due := w.due(KindCommand, id)
	if len(due) != 1 {
		w.t.Fatalf("%s has %+v due", id, due)
	}
	w.must(w.book.Do(due[0], satelle, "host-1"))
	return Brought{Item: id, Revision: "rev-" + id}
}

var startsApplying = []string{"substrate.toml", `start = "propose"`, `start = "apply"`, "substrate.toml", "[steps.apply]\nneeds = [\"validate\", \"review\"]", "[steps.apply]"}

func TestAC1TheWorkflowThatAppliesIsCheckedAndMayHaveAnyName(t *testing.T) {
	t.Parallel()
	set := ruled(t, "aaa", "substrate.toml", `name = "substrate"`, `name = "kringle"`, "factory.toml", `workflow = "substrate"`, `workflow = "kringle"`)
	set.Applies.Workflow = "kringle"
	if _, err := Check(set); err != nil {
		t.Fatalf("AC1: a workflow of any name: %v", err)
	}
	for want, change := range map[string]func(*Set){
		`the workflow that applies commits of the factory is "gone", which does not exist`: func(s *Set) { s.Applies.Workflow = "gone" },
		"workflow substrate has no step with a command": func(s *Set) {
			step := s.Workflows["substrate"].Steps["apply"]
			step.Command, step.Person = "", "ann"
			s.Workflows["substrate"].Steps["apply"] = step
		},
		"a queue starts workflow release":                   func(s *Set) { s.Applies.Workflow = "release" },
		"neither the default nor a rule of workflows leads": func(s *Set) { s.Rules.Rule = nil },
		"nobody is named who applies":                       func(s *Set) { s.Applies.By = nil },
	} {
		set := ruled(t, "aaa")
		change(set)
		if _, err := Check(set); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("AC1: %v does not hold %q", err, want)
		}
	}
}

func TestAC2ATaskATrialAnEndedStoryAndAnOvertakenOneDoNotApply(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	set := ruled(t, "aaa", startsApplying...)
	set.Trial = &Trials{Ends: []string{"apply"}}
	w.appliedFirst(set)
	next := ruled(t, "bbb", startsApplying...)
	how := w.applying("sto_1")
	w.refused(w.brings(next, Brought{}, owner), "only a step of a story in workflow substrate applies a commit of the factory: raise a story that workflow substrate takes")
	w.refused(w.brings(next, how, owner), "only a step of a story")
	w.refused(w.brings(next, Brought{Item: "sto_1", Revision: "another"}, satelle), "is at revision rev-sto_1 and not at another")

	w.create("sto_2", Created{Category: "substrate", Repository: "child"})
	w.refused(w.brings(next, w.underWay("sto_2"), satelle), `is for repository "child", and the factory is repository factory`)
	w.create("sto_3", Created{Category: "substrate", Repository: "factory"})
	w.refused(w.brings(next, Brought{Item: "sto_3"}, satelle), "no command of a step of sto_3 is under way")
	w.create("sto_4", Created{Workflow: "delivery", Repository: "factory"})
	w.refused(w.brings(next, Brought{Item: "sto_4"}, satelle), "is in workflow delivery, and only workflow substrate applies")
	tried := ruled(t, "ccc", startsApplying...)
	w.try("sto_5", tried, Created{Category: "substrate", Repository: "factory"})
	w.refused(w.brings(next, Brought{Item: "sto_5"}, satelle), "sto_5 is a trial")
	w.must(w.book.record(satelle, "", func() (entry, error) {
		return w.book.create("tsk_1", "apply", Created{Workflow: "substrate", Version: w.book.f.applied.Current, Queue: "release"})
	}))
	w.refused(w.brings(next, Brought{Item: "tsk_1"}, satelle), "tsk_1 is a task")

	_, err := w.book.Bring(next, how, "sha256:another", satelle)
	if !errors.Is(err, ErrOvertaken) {
		t.Errorf("AC2: another commit was applied since, and it says %v", err)
	}
	w.must(w.brings(next, how, satelle))
	applied, _ := w.fold()
	if got := applied.Brought[applied.Current]; got != how || applied.Sets[applied.Current].Source != "bbb" {
		t.Errorf("AC6: the ledger says %+v", got)
	}
	w.must(w.book.Finish(Result{Item: "sto_1", Visit: 1, Attempt: 1, Revision: "rev-sto_1", Report: Report{Verdict: Passed}}, satelle))
	w.settle()
	if it := w.item("sto_1"); !it.Ended {
		t.Fatal(w.history("sto_1"))
	}
	w.refused(w.brings(ruled(t, "ddd"), how, satelle), "sto_1 ended at done")
}

func TestAC4FirstAndRepairNeedAPersonInByAReasonAndEvidence(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	set, next := ruled(t, "aaa", startsApplying...), ruled(t, "bbb", startsApplying...)
	agent := Actor{Name: "ann", Kind: "agent", Roles: []string{"owner", Orchestrator}}
	first, repair := Brought{As: AsFirst, Reason: "a new factory"}, Brought{As: AsRepair, Reason: "it is broken"}
	w.refused(w.brings(set, Brought{}, owner), "with --first REASON")
	w.refused(w.brings(set, first, bystander), "only owner applies a commit without a story")
	w.refused(w.brings(set, first, agent), "only owner applies a commit without a story")
	w.refused(w.brings(set, Brought{As: AsFirst}, owner), "needs a reason")
	w.refused(w.brings(loaded(t, factoryDir), first, owner), "needs no exception")
	signedIn := func(name, account string) Actor {
		return Actor{Name: name, Kind: owner.Kind, SignedIn: account}
	}
	w.refused(w.brings(set, first, signedIn(owner.Name, "cy")), "only owner applies a commit without a story")
	w.must(w.brings(set, first, signedIn("cy", owner.Name)))
	w.refused(w.brings(next, first, owner), "commit aaa is applied, so this is not the first one")

	w.refused(w.brings(next, repair, owner), "there is nothing to repair")
	how := w.applying("sto_1")
	repair.Item = how.Item
	w.refused(w.brings(next, repair, owner), "sto_1 does not stand still at apply")
	w.must(w.book.Pause("sto_1", "", w.now().AddDate(0, 0, 1), "the step hangs", orchestrator))
	w.refused(w.brings(next, repair, bystander), "only owner")
	w.refused(w.brings(next, repair, agent), "only owner")
	w.refused(w.brings(next, repair, signedIn(owner.Name, "cy")), "only owner")
	w.refused(w.brings(next, Brought{As: AsRepair, Item: "sto_1"}, owner), "needs a reason")
	w.must(w.brings(next, repair, signedIn("cy", owner.Name)))
	applied, _ := w.fold()
	if got := applied.Brought[applied.Current]; got.As != AsRepair || got.Reason != "it is broken" || !strings.Contains(got.Cannot, "sto_1 is at apply") || !strings.Contains(got.Cannot, "the step hangs") {
		t.Errorf("AC4: the ledger says %+v", got)
	}

	w.create("sto_2", Created{Category: "substrate", Repository: "factory"})
	w.must(w.book.Move("sto_2", "blocked", "", "", owner))
	w.must(w.brings(ruled(t, "ccc"), Brought{As: AsRepair, Reason: "parked", Item: "sto_2"}, owner))
	w.must(w.brings(ruled(t, "ddd"), Brought{As: AsRepair, Reason: "unread", Cannot: "it cannot be loaded"}, owner))
}

func TestAC6AnApplyFromBeforeTheRecordNamedItsStoryStillFolds(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	events, _ := w.store.Read(0)
	var said map[string]json.RawMessage
	w.must(json.Unmarshal([]byte(events[0].Evidence), &said))
	if _, ok := said["Brought"]; ok {
		t.Error("an apply that no story brought has something new in its record")
	}
	applied, _ := w.fold()
	if got := applied.Brought[applied.Current].String(); got != "brought by no story" {
		t.Errorf("AC6: %q", got)
	}
}

func TestTheReleaseBeforeReadsAnApplyAsItDidWithoutTheWordsForASession(t *testing.T) {
	t.Parallel()
	var before []reflect.StructField
	for _, f := range reflect.VisibleFields(reflect.TypeFor[Set]()) {
		if f.Name != "SessionWords" {
			before = append(before, f)
		}
	}
	for _, has := range []bool{false, true} {
		set := loaded(t, factoryDir)
		without, err := json.Marshal(set)
		if err != nil {
			t.Fatal(err)
		}
		set.SessionWords = &has
		w := newWorld(t, set)
		events, err := w.store.Read(0)
		w.must(err)
		var said struct{ Set json.RawMessage }
		w.must(json.Unmarshal([]byte(events[0].Evidence), &said))
		var now Set
		w.must(json.Unmarshal(said.Set, &now))
		if now.SessionWords == nil || *now.SessionWords != has {
			t.Errorf("%v is recorded, and it is read from %s", has, said.Set)
		}
		old := reflect.New(reflect.StructOf(before)).Interface()
		w.must(json.Unmarshal(said.Set, old))
		read, err := json.Marshal(old)
		w.must(err)
		if string(read) != string(without) {
			t.Errorf("with %v the release before reads\n%s\nand without it\n%s", has, read, without)
		}
	}
}
