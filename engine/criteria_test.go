package engine

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	criteriaTable = "[criteria]\nmatch = '(?m)^- (AC\\d+):'\n\n[depends]"
	twoCriteria   = "It works.\n\n- AC1: It starts.\n- AC2: It ends, as AC1 does.\n- AC1: It starts, said twice.\n"
)

func byCriteria(t *testing.T, changes ...string) *Set {
	t.Helper()
	return loaded(t, edited(t, append([]string{"factory.toml", "[depends]", criteriaTable,
		"factory.toml", `review = "code-review"`, "review = \"code-review\"\ncriteria = true",
		"factory.toml", `start = "auto"`, `start = "person"`}, changes...)...))
}

func onCriteria(v Verdict, reason string, list ...Criterion) Report {
	return Report{Verdict: v, Reason: reason, Criteria: list}
}

func met(name string) Criterion { return Criterion{name, Met, "TestOf" + name} }

func (w *world) judgedBy(id, gate string) (list []Result) {
	w.t.Helper()
	events, err := w.store.Read(0)
	w.must(err)
	for _, e := range events {
		if e.Subject == id && e.Operation == OpFinished {
			w.must(with(e, func(r Result) {
				if r.Gate == gate {
					list = append(list, r)
				}
			}))
		}
	}
	return list
}

func (w *world) criteria(id string) []Judged {
	w.t.Helper()
	applied, state := w.fold()
	return applied.Criteria(*state.Items[id])
}

func TestAVerdictOnOtherCriteriaThanThoseOfTheStoryDoesNotCount(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		report Report
		reason string
	}{
		"one is left out":           {onCriteria(Passed, "fine", met("AC2")), "gate review leaves out criterion AC1, and that does not count; its reason was: fine"},
		"all are left out":          {onCriteria(Failed, "poor"), "gate review leaves out criterion AC1, and that does not count; its reason was: poor"},
		"one is unknown":            {onCriteria(Passed, "fine", met("AC1"), met("AC2"), met("AC3")), "criterion AC3, which the text does not have"},
		"one is there twice":        {onCriteria(Passed, "fine", met("AC1"), met("AC2"), met("AC2")), "gives two verdicts on criterion AC2"},
		"a word is unknown":         {onCriteria(Passed, "fine", met("AC1"), Criterion{"AC2", "nearly", "x"}), `says "nearly" of criterion AC2`},
		"nothing shows it":          {onCriteria(Passed, "fine", met("AC1"), Criterion{"AC2", Met, " "}), "does not say what shows criterion AC2"},
		"it broke off with no word": {onCriteria(Cannot, "the session broke off"), "the session broke off"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, byCriteria(t))
			w.reports["code-review"] = []Report{c.report}
			w.create("sto_1", Created{Text: twoCriteria})
			w.settle()
			list := w.judgedBy("sto_1", "review")
			if w.item("sto_1").Step != "blocked" || len(list) != 1 {
				t.Fatal(w.history("sto_1"))
			}
			if r := list[0]; r.Verdict != Cannot || !strings.Contains(r.Reason, c.reason) || r.Criteria != nil || r.Worded != 0 {
				t.Errorf("%+v", r)
			}
			if kept := w.criteria("sto_1"); len(kept) != 2 || kept[0].Says() != "not judged" || kept[1].Says() != "not judged" {
				t.Errorf("%+v", kept)
			}
		})
	}
}

func TestACriterionThatIsNotMetFailsTheGateWhateverTheAgentSays(t *testing.T) {
	t.Parallel()
	const plan = "agent = \"planner\"\nskill = \"plan\""
	for _, verdict := range []Verdict{Passed, Failed, Cannot} {
		for _, word := range []Ruling{NotMet, CannotTell} {
			t.Run(string(verdict)+" and "+string(word), func(t *testing.T) {
				t.Parallel()
				w := newWorld(t, byCriteria(t, "delivery.toml", plan, plan+"\ncriteria = true"))
				poor := onCriteria(verdict, "all in all", Criterion{"AC2", word, "no test ends it"}, met("AC1"))
				good := onCriteria(Passed, "fine", met("AC1"), met("AC2"))
				w.reports["plan"] = []Report{poor, good}
				w.reports["code-review"] = []Report{poor, good}
				w.create("sto_1", Created{Text: twoCriteria})
				w.settle()
				w.went("sto_1", "backlog pass plan fail plan pass code pass unit-tests pass pr pass approval fail code pass unit-tests pass pr pass approval pass approved")
				want := "AC2 " + string(word) + ": no test ends it; all in all"
				for _, gate := range []string{"", "review"} {
					failed := false
					for _, r := range w.judgedBy("sto_1", gate) {
						failed = failed || r.Verdict == Failed && r.Reason == want && reflect.DeepEqual(r.Criteria, []Criterion{met("AC1"), {"AC2", word, "no test ends it"}})
					}
					if !failed {
						t.Errorf("no result of %q says %q\n%s", gate, want, w.history("sto_1"))
					}
				}
				told := 0
				for _, m := range w.moves("sto_1") {
					if m.Cause == CauseFail && strings.Contains(m.Reason, want) {
						told++
					}
				}
				if told != 2 {
					t.Errorf("%d moves say why\n%s", told, w.history("sto_1"))
				}
			})
		}
	}
}

func TestAStepThatAsksTheOperatorGivesNoVerdictOnTheCriteria(t *testing.T) {
	t.Parallel()
	const plan = "agent = \"planner\"\nskill = \"plan\""
	w := newWorld(t, byCriteria(t, "delivery.toml", plan, plan+"\ncriteria = true"))
	call := &Call{Kind: CallDo, Title: "Open it", Reason: "only a person may", Steps: []string{"Go there"}}
	w.reports["plan"] = []Report{{Verdict: Failed, Reason: "the action cannot be read", Asked: true}, {Call: call, Reason: "I need it", Criteria: []Criterion{{"AC1", CannotTell, "x"}}, Asked: true}}
	w.create("sto_1", Created{Text: twoCriteria})
	w.settle()
	w.went("sto_1", "backlog pass plan fail plan")
	if it := w.item("sto_1"); it.Call == nil || it.Call.Title != "Open it" || it.Criteria != nil {
		t.Fatalf("%+v\n%s", it.Call, w.history("sto_1"))
	}
	if list := w.judgedBy("sto_1", ""); len(list) != 1 || list[0].Verdict != Failed || list[0].Reason != "the action cannot be read" {
		t.Errorf("%+v", list)
	}
}

func TestTheLedgerSaysForWhichTextACriterionWasJudged(t *testing.T) {
	t.Parallel()
	w := newWorld(t, byCriteria(t))
	last := func(op string) uint64 {
		var seq uint64
		for _, e := range w.store.events {
			if e.Subject == "sto_1" && e.Operation == op {
				seq = e.Sequence
			}
		}
		return seq
	}
	w.reports["code-review"] = []Report{onCriteria(Passed, "fine", met("AC2"), met("AC1"))}
	w.create("sto_1", Created{Title: "one", Text: twoCriteria})
	w.settle()
	first := w.judgedBy("sto_1", "review")
	if len(first) != 1 || first[0].Worded != last(OpCreated) || !reflect.DeepEqual(first[0].Criteria, []Criterion{met("AC1"), met("AC2")}) {
		t.Fatalf("%+v\n%s", first, w.history("sto_1"))
	}
	at := w.now()
	w.pass(time.Hour)
	w.must(w.book.Reword("sto_1", Created{Title: "one", Text: twoCriteria + "- AC3: It is quick.\n"}, owner))
	kept := w.criteria("sto_1")
	if len(kept) != 3 || kept[0].Says() != "met, for an earlier text" || kept[1].Says() != "met, for an earlier text" || kept[2].Says() != "not judged" {
		t.Fatalf("%+v", kept)
	}
	if !kept[0].At.Equal(at) || kept[0].Gate != "review" || kept[0].Step != "approval" || kept[0].Shown != "TestOfAC1" {
		t.Errorf("%+v", kept[0])
	}
	w.reports["code-review"] = []Report{onCriteria(Passed, "fine", met("AC1"), met("AC2"), met("AC3"))}
	w.settle()
	if list := w.judgedBy("sto_1", "review"); len(list) != 2 || list[1].Worded != last(OpReworded) || list[0].Worded == list[1].Worded {
		t.Fatalf("%+v\n%s", list, w.history("sto_1"))
	}
	for _, j := range w.criteria("sto_1") {
		if j.Says() != "met" || j.Step != "approved" {
			t.Errorf("%+v", j)
		}
	}
}

func TestACriterionIsWhatTheFactorySaysItIs(t *testing.T) {
	t.Parallel()
	const text = "Rule speed. It is quick.\nRule R-2. It is small.\n- AC1: no rule here\n"
	rules := strings.Replace(criteriaTable, `(?m)^- (AC\d+):`, `(?m)^Rule ([\w-]+)\.`, 1)
	for name, c := range map[string]struct {
		table, text string
		want        []string
	}{
		"other names":           {rules, text, []string{"speed", "R-2"}},
		"no table":              {"[depends]", twoCriteria, nil},
		"a text without any":    {rules, twoCriteria, nil},
		"an item with no words": {rules, "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, loaded(t, edited(t, "factory.toml", "[depends]", c.table,
				"factory.toml", `review = "code-review"`, "review = \"code-review\"\ncriteria = true",
				"factory.toml", `start = "auto"`, `start = "person"`)))
			var asked []string
			w.loop.Runners[KindCold] = fake(func(_ context.Context, a Action) Report {
				r := Report{Verdict: Passed, Session: "cold-" + a.Gate, Family: "second"}
				if a.Gate == "review" {
					asked = a.Criteria
					for _, name := range a.Criteria {
						r.Criteria = append(r.Criteria, met(name))
					}
				}
				return r
			})
			w.create("sto_1", Created{Text: c.text})
			w.settle()
			if w.item("sto_1").Step != "approved" || !reflect.DeepEqual(asked, c.want) || len(w.criteria("sto_1")) != len(c.want) {
				t.Errorf("it was asked for %q\n%s", asked, w.history("sto_1"))
			}
			if c.want == nil {
				for _, e := range w.store.events {
					if e.Subject == "sto_1" && strings.Contains(e.Evidence, `"Criteria"`) {
						t.Errorf("the ledger holds %s", e.Evidence)
					}
				}
			}
		})
	}
}
