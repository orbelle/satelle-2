package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func gathers(t *testing.T, changes ...string) *world {
	t.Helper()
	w := branched(t, append([]string{
		"release.toml", `start = "merge"`, `start = "gather"`,
		"release.toml", "[steps.merge]", "[steps.gather]\ncommand = \"gather\"\npass = \"merge\"\nfail = \"blocked\"\n\n[steps.merge]",
		"factory.toml", `start = "auto"`, `start = "person"`,
		"factory.toml", "max = 5", "max = 1",
	}, changes...)...)
	runner := w.loop.Runners[KindCommand]
	w.loop.Runners[KindCommand] = fake(func(ctx context.Context, a Action) Report {
		if a.Command == "gather" {
			r, _ := w.next("gather "+a.Item, a)
			return r
		}
		return runner.Run(ctx, a)
	})
	return w
}

func (w *world) inQueue(ids ...string) {
	w.t.Helper()
	for _, id := range ids {
		w.create(id, Created{Repository: "child"})
	}
	w.settle()
	for _, id := range ids {
		w.at(id, "approved")
	}
}

func (w *world) carriesOut(report Report) (task string) {
	w.t.Helper()
	a := w.queued(KindOffer)
	w.reports["gather "+a.Item] = []Report{report}
	w.must(w.book.Start(a, owner))
	return a.Item
}

func takes(ids ...string) Report {
	r := Report{Verdict: Passed}
	for _, id := range ids {
		r.Along = append(r.Along, Along{Item: id, Reason: "it changes the same lines"})
	}
	return r
}

func (w *world) gathered(task string) (r Result) {
	w.t.Helper()
	for _, e := range w.store.events {
		if e.Subject == task && e.Operation == OpFinished && e.Station == "gather" {
			w.must(with(e, func(v Result) { r = v }))
		}
	}
	return r
}

func TestAStepsScriptNamesWhatItsTaskTakesAlong(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	c := Commands{Scripts: func(string) string { return dir }, Work: func(string) string { return dir }}
	script := "#!/bin/sh\nif [ -z \"${SATELLE_TAKE_ALONG:-}\" ]; then echo no file; exit 0; fi\n" +
		"printf 'sto_1\\n\\nsto_2 its own reason\\n' > \"$SATELLE_TAKE_ALONG\"\necho first\necho they conflict\n"
	if err := os.WriteFile(filepath.Join(dir, "script"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	r := c.Run(t.Context(), Action{Command: "script"})
	if want := []Along{{Item: "sto_1", Reason: "they conflict"}, {Item: "sto_2", Reason: "its own reason"}}; r.Verdict != Passed || !slices.Equal(r.Along, want) {
		t.Errorf("%+v does not name %+v", r, want)
	}
	if r := c.Run(t.Context(), Action{Command: "script", Gate: "unit"}); r.Reason != "no file" || r.Along != nil {
		t.Errorf("the script of a gate is given the file: %+v", r)
	}
}

func TestWhatAScriptThatDidNotPassNamesStaysInItsQueue(t *testing.T) {
	t.Parallel()
	for _, verdict := range []Verdict{Failed, Cannot} {
		w := gathers(t)
		w.inQueue("sto_1", "sto_2")
		report := takes("sto_2")
		report.Verdict, report.Reason = verdict, "it broke off"
		task := w.carriesOut(report)
		w.settle()
		w.at(task, "blocked")
		if got := w.item(task); got.Last.Reason != "it broke off; what it named to take along is ignored, because it did not pass" || len(got.Carries) != 1 {
			t.Errorf("%s: it carries %v: %s", verdict, got.Carries, got.Last.Reason)
		}
		if it := w.item("sto_2"); it.Task != "" || it.Step != "approved" {
			t.Errorf("%s: sto_2 is at %s, carried by %q", verdict, it.Step, it.Task)
		}
		if due := w.due(KindWait, ""); len(due) != 1 || !strings.HasPrefix(due[0].Reason, "queue release holds 1 ") {
			t.Errorf("%s: the queue does not hold it: %+v", verdict, due)
		}
	}
}

func TestAWaitingItemThatIsNamedLeavesItsQueueForTheTask(t *testing.T) {
	t.Parallel()
	w := gathers(t)
	w.inQueue("sto_1", "sto_2")
	w.exits("merge-candidate", 75)
	task := w.carriesOut(takes("sto_2", "sto_2"))
	w.settle()
	w.at(task, "blocked")
	it := w.item("sto_2")
	if carries := w.item(task).Carries; len(carries) != 2 || carries[1].Item != "sto_2" || carries[1].Revision.ID != it.Revision.ID || it.Revision.ID == "" {
		t.Fatalf("the task carries %+v", carries)
	}
	if it.Task != task || it.Step != "approved" {
		t.Fatalf("sto_2 is at %s, carried by %q", it.Step, it.Task)
	}
	if due := slices.Concat(w.due(KindOffer, ""), w.due(KindWait, "")); len(due) != 0 {
		t.Fatalf("the queue still holds it: %+v", due)
	}
	const reason = "it changes the same lines"
	if got, want := w.gathered(task).Along, []Along{{Item: "sto_2", Reason: reason}, {Item: "sto_2", Reason: reason, Refused: "it is named earlier in the file"}}; !slices.Equal(got, want) {
		t.Fatalf("the ledger holds %+v", got)
	}
	w.must(w.book.Move(task, Prior, "", "go on", owner))
	w.settle()
	w.at(task, "done")
	if got := w.state("deployed"); !strings.Contains(got, "the change of sto_1") || !strings.Contains(got, "the change of sto_2") {
		t.Fatalf("deployed %q", got)
	}
}

func TestAnItemThatMayNotBeTakenAlongStaysAndTheLedgerSaysWhy(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		why    string
		before func(*world)
	}{
		"another task carries it": {"it is carried by tsk_00000001", func(w *world) {
			w.inQueue("sto_2")
			w.carriesOut(Report{Verdict: Cannot, Reason: "it waits for a person"})
		}},
		"its step has no queue": {"it waits in no queue, and is at blocked", func(w *world) {
			w.inQueue("sto_2")
			w.must(w.book.Move("sto_2", "blocked", "", "stop", owner))
		}},
		"it ended": {"it waits in no queue, and is at cancelled", func(w *world) {
			w.inQueue("sto_2")
			w.must(w.book.Move("sto_2", "cancelled", "", "not wanted", owner))
			w.settle()
			w.at("sto_2", "cancelled")
		}},
		"it is on hold": {"it waits in no queue, and is at approved", func(w *world) {
			w.inQueue("sto_2")
			w.must(w.book.Pause("sto_2", "", time.Time{}, "later", orchestrator))
		}},
		"there is none": {"there is no such item", func(*world) {}},
		"another repository": {`it is of repository "site", and tsk_00000001 is of "child"`, func(w *world) {
			w.inQueue("sto_1")
			w.create("sto_2", Created{Repository: "site"})
			w.settle()
			w.at("sto_2", "approved")
		}},
		"another branch": {"it is of branch release/1, and tsk_00000001 is of the default branch", func(w *world) {
			w.inQueue("sto_1")
			w.onBranch("sto_2", "release/1")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := gathers(t, "factory.toml", "at_once = 1", "at_once = 2")
			c.before(w)
			_, state := w.fold()
			if state.Items["sto_1"] == nil {
				w.inQueue("sto_1")
			}
			_, state = w.fold()
			was := state.Items["sto_2"]
			task := w.carriesOut(takes("sto_2"))
			if got := w.item(task).Carries; len(got) != 1 || got[0].Item != "sto_1" {
				t.Fatalf("the task starts with %+v", got)
			}
			w.settle()
			w.at(task, "done")
			if got, want := w.gathered(task).Along, []Along{{Item: "sto_2", Reason: "it changes the same lines", Refused: c.why}}; !slices.Equal(got, want) {
				t.Errorf("the ledger holds %+v", got)
			}
			if was == nil {
				return
			}
			if it := w.item("sto_2"); it.Step != was.Step || it.Task != was.Task {
				t.Errorf("it is at %s and carried by %q, and was at %s and carried by %q", it.Step, it.Task, was.Step, was.Task)
			}
		})
	}
}

func TestAtTheEndOfItsTaskAnItemTakenAlongGoesWhereTheOthersGo(t *testing.T) {
	t.Parallel()
	approved := strings.TrimSuffix(straight, " pass done")
	for carried, want := range map[string]string{
		"pass":  straight,
		"fail":  approved + " fail code pass unit-tests pass pr pass approval pass approved",
		"queue": approved,
	} {
		t.Run(carried, func(t *testing.T) {
			t.Parallel()
			w := gathers(t, "release.toml", `carried = "pass"`, fmt.Sprintf("carried = %q", carried))
			w.inQueue("sto_1", "sto_2")
			task := w.carriesOut(takes("sto_2"))
			w.settle()
			w.at(task, "done")
			for _, id := range []string{"sto_1", "sto_2"} {
				w.went(id, want)
				if it := w.item(id); it.Task != "" {
					t.Errorf("%s is still carried by %s", id, it.Task)
				}
			}
		})
	}
}

func TestAnItemTakenAlongAndPutBackIsNotJudgedAgain(t *testing.T) {
	t.Parallel()
	w := gathers(t, "release.toml", `carried = "pass"`, `carried = "queue"`)
	w.inQueue("sto_1", "sto_2")
	started := func() (n int) {
		for _, e := range w.store.events {
			if e.Subject == "sto_2" && e.Operation == OpStarted && e.ActorKind == ledger.KindSatelle {
				n++
			}
		}
		return n
	}
	results, before := w.item("sto_2").Results, started()
	w.exits("merge-candidate", 75)
	task := w.carriesOut(takes("sto_2"))
	w.settle()
	if got := w.item("sto_2").Task; got != task {
		t.Fatalf("it is carried by %q and not by %s", got, task)
	}
	w.must(w.book.Move(task, Prior, "", "go on", owner))
	w.settle()
	w.at(task, "done")
	if got := w.item("sto_2").Results; len(results) == 0 || !reflect.DeepEqual(got, results) {
		t.Errorf("its results are %+v and were %+v", got, results)
	}
	if after := started(); after != before {
		t.Errorf("%d gates or steps were started again", after-before)
	}
	if a := w.queued(KindOffer); !strings.HasPrefix(a.Reason, "queue release holds 2 ") {
		t.Errorf("the queue does not offer both again: %s", a.Reason)
	}
}
