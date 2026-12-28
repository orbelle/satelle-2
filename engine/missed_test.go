package engine

import (
	"slices"
	"strings"
	"testing"
)

func TestAMissedCommandLeavesTheEvidenceOfTheNextStartAsItWas(t *testing.T) {
	t.Parallel()
	const sentBack, wrong = "the plan names no test", "/wrong/vet is not there"
	const told = "plan-review failed: " + sentBack
	for _, c := range []struct {
		name  string
		ended Report
		want  string
	}{
		{"missed", Report{Verdict: Cannot, Reason: wrong, Missed: "/wrong/vet"}, told},
		{"another cause", Report{Verdict: Cannot, Reason: wrong}, wrong},
		{"failed", Report{Verdict: Failed, Reason: wrong, Missed: "/wrong/vet"}, wrong},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, loaded(t, factoryDir))
			w.reports["plan"] = []Report{{Verdict: Passed}, c.ended}
			w.reports["plan-review"] = []Report{{Verdict: Failed, Reason: sentBack}}
			w.create("sto_1", Created{})
			if c.ended.Verdict == Cannot {
				w.until("sto_1", "blocked")
				if last := w.item("sto_1").Last; !strings.Contains(last.Reason, wrong) {
					t.Errorf("it was set aside with %q", last.Reason)
				}
				w.must(w.book.Move("sto_1", Prior, "", "go on", owner))
			}
			w.until("sto_1", "done")
			var plans []Action
			for _, a := range w.seen {
				if a.Skill == "plan" {
					plans = append(plans, a)
				}
			}
			if len(plans) != 3 || !slices.Equal(plans[1].Evidence, []string{told}) || !slices.Equal(plans[2].Evidence, []string{c.want}) {
				t.Errorf("the runs of the plan were given %+v", plans)
			}
			if kept := strings.Contains(w.history("sto_1"), `"Missed":`); kept != (c.name == "missed") {
				t.Errorf("the ledger names a missed command: %t", kept)
			}
		})
	}
}
