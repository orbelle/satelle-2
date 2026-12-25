package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	upkeep = "name = \"upkeep\"\nstart = \"clean\"\n\n[steps.clean]\ncommand = \"clean\"\ngates = [\"swept\"]\npass = \"report\"\n\n" +
		"[steps.report]\ncommand = \"report\"\npass = \"over\"\n\n[steps.over]\nend = true\n\n[steps.broken]\nend = true\ncarried = \"fail\"\n\n[gates.swept]\ncommand = \"swept\"\n\n"
	hourly  = "[schedules.tidy]\nworkflow = \"upkeep\"\nevery = \"1h\"\non = \"factory\"\nrepository = \"child\"\n"
	nightly = "[schedules.tidy]\nworkflow = \"upkeep\"\nat = \"02:30\"\nzone = \"Europe/Berlin\"\non = \"factory\"\nrepository = \"child\"\n"
)

var eachMachine = strings.Replace(hourly, OnFactory, OnMachine, 1)

func scheduling(t *testing.T, text string, changes ...string) *Set {
	t.Helper()
	dir := edited(t, changes...)
	if err := os.WriteFile(filepath.Join(dir, "upkeep.toml"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return loaded(t, dir)
}

type upkept struct {
	*world
	scripts string
}

func newUpkept(t *testing.T, text string) *upkept {
	t.Helper()
	return keptUp(t, scheduling(t, text))
}

func keptUp(t *testing.T, set *Set) *upkept {
	t.Helper()
	if _, err := Check(set); err != nil {
		t.Fatal(err)
	}
	w := &upkept{newWorld(t, set), t.TempDir()}
	for _, name := range []string{"clean", "swept", "report"} {
		w.script(name, "echo "+name)
	}
	w.runs(w.loop)
	w.serve("host 1")
	return w
}

func (w *upkept) script(name, text string) {
	w.t.Helper()
	w.must(writeScript(filepath.Join(w.scripts, name), []byte("#!/bin/sh\necho x >> \"$WORLD/ran/"+name+"\"\n"+text+"\n")))
}

func (w *upkept) runs(l *Loop) {
	l.Runners[KindCommand] = Commands{Scripts: func(string) string { return w.scripts }, Work: w.work, Env: []string{"WORLD=" + w.dir}}
}

func (w *upkept) serve(there ...string) { w.keeps(there, there) }

func (w *upkept) keeps(there, kept []string) {
	w.loop.Machines = func() ([]string, []string, bool) { return there, kept, true }
}

func (w *upkept) later(d time.Duration) {
	w.t.Helper()
	w.pass(d)
	w.settle()
}

func (w *upkept) made() (items []*Item) {
	w.t.Helper()
	_, state := w.fold()
	for _, id := range state.Order {
		if state.Items[id].Run != nil {
			items = append(items, state.Items[id])
		}
	}
	return items
}

func (w *upkept) count(want int, when string) {
	w.t.Helper()
	if got := len(w.made()); got != want {
		w.t.Fatalf("%s: %d runs, want %d", when, got, want)
	}
}

func (w *upkept) rows(there ...string) []Scheduled {
	w.t.Helper()
	applied, state := w.fold()
	return Schedules(applied, state, w.now(), there, nil)
}

func (w *upkept) stopped(gone ...string) []Entry {
	w.t.Helper()
	applied, state := w.fold()
	due, err := w.book.Due()
	w.must(err)
	for _, v := range Views(applied, state, due, w.now(), gone) {
		if v.Kind == InStopped {
			return v.Entries
		}
	}
	return nil
}

func (w *upkept) starts(machine string, serving []string, by Actor) error {
	_, err := w.book.StartSchedule("tidy", machine, serving, w.newID, by)
	return err
}

func TestAScheduleMakesATaskEachTimeItsIntervalHasPassed(t *testing.T) {
	t.Parallel()
	w := newUpkept(t, upkeep+hourly)
	w.later(59 * time.Minute)
	w.count(0, "before the first hour has passed")
	w.later(time.Minute)
	w.count(1, "after an hour")
	w.later(59 * time.Minute)
	w.count(1, "before the second hour has passed")
	w.later(time.Minute)
	w.count(2, "after two hours")
	for _, it := range w.made() {
		if it.Workflow != "upkeep" || it.Repository != "child" || !it.Ended || it.Step != "over" || it.Run.Cause != CausePass || it.Raised.Kind != ledger.KindSatelle {
			t.Errorf("%+v %+v", it, it.Run)
		}
	}

	_, err := w.book.Apply(scheduling(t, upkeep+strings.Replace(hourly, "1h", "2h", 1)), owner)
	w.must(err)
	w.later(119 * time.Minute)
	w.count(2, "with another interval, before it has passed")
	w.later(time.Minute)
	w.count(3, "with another interval, when it has passed")

	none := newUpkept(t, upkeep)
	none.later(1000 * time.Hour)
	none.count(0, "without a schedule")
}

func TestAScheduleRunsOnceADayAtItsTimeInItsZone(t *testing.T) {
	t.Parallel()
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	for _, from := range []time.Time{time.Date(2026, 3, 27, 12, 0, 0, 0, zone), time.Date(2026, 10, 23, 12, 0, 0, 0, zone)} {
		w := newUpkept(t, upkeep)
		w.clock = from
		_, err := w.book.Apply(scheduling(t, upkeep+nightly), owner)
		w.must(err)
		for w.now().Before(from.AddDate(0, 0, 4)) {
			w.later(10 * time.Minute)
		}
		var began, days []string
		for _, it := range w.made() {
			at := it.Run.Began.In(zone)
			began, days = append(began, at.Format("15:04")), append(days, at.Format("02"))
		}
		if len(began) != 4 || len(slices.Compact(days)) != 4 || began[0] != "02:30" || began[2] != "02:30" && began[1] != "02:30" || began[3] != "02:30" {
			t.Errorf("from %s it ran on %v at %v", from, days, began)
		}
	}
}

func TestAScheduleThatCannotRunIsRefused(t *testing.T) {
	t.Parallel()
	at := strings.Replace(hourly, "every = \"1h\"", "at = \"03:30\"\nzone = \"Europe/Berlin\"", 1)
	for want, text := range map[string]string{
		`schedule tidy: workflow "none" does not exist`:                    upkeep + strings.Replace(hourly, `"upkeep"`, `"none"`, 1),
		`schedule tidy: workflow "" does not exist`:                        upkeep + strings.Replace(hourly, "workflow = \"upkeep\"\n", "", 1),
		`schedule tidy: on is ""`:                                          upkeep + strings.Replace(hourly, "on = \"factory\"\n", "", 1),
		`schedule tidy: on is "moon", not factory or machine`:              upkeep + strings.Replace(hourly, OnFactory, "moon", 1),
		`schedule tidy: repository is ""`:                                  upkeep + strings.Replace(hourly, "repository = \"child\"\n", "", 1),
		`schedule tidy: repository is "attic"`:                             upkeep + strings.Replace(hourly, "child", "attic", 1),
		"schedule tidy: it needs either every, which is above 0, or at":    upkeep + strings.Replace(hourly, "1h", "0s", 1),
		"tidy: it needs either every, which is above 0, or at":             upkeep + strings.Replace(at, "at =", "every = \"1h\"\nat =", 1),
		"schedule tidy: it has zone, and only a time of day has one":       upkeep + hourly + "zone = \"UTC\"\n",
		`schedule tidy: at is "3:30"`:                                      upkeep + strings.Replace(at, "03:30", "3:30", 1),
		`schedule tidy: at is "25:00"`:                                     upkeep + strings.Replace(at, "03:30", "25:00", 1),
		`schedule tidy: zone is ""`:                                        upkeep + strings.Replace(at, "zone = \"Europe/Berlin\"\n", "", 1),
		`schedule tidy: zone is "Mars/Base"`:                               upkeep + strings.Replace(at, "Europe/Berlin", "Mars/Base", 1),
		"tidy: workflow delivery, step approved: it has queue or branches": upkeep + strings.Replace(hourly, `"upkeep"`, `"delivery"`, 1),
		"tidy: workflow upkeep, step clean: it has prime":                  strings.Replace(upkeep, "command = \"clean\"", "command = \"clean\"\nprime = true", 1) + eachMachine,
		"tidy: workflow upkeep has waits or look":                          strings.Replace(upkeep, "start = \"clean\"", "start = \"clean\"\nwaits = \"report\"", 1) + hourly,
		"tidy: workflow upkeep applies commits of the factory":             upkeep + hourly + "\n[workflows]\ndefault = \"upkeep\"\n",
	} {
		dir := edited(t, "factory.toml", "[workflows]\ndefault = \"delivery\"\n\n[[workflows.rule]]\ncategory = \"substrate\"\nworkflow = \"substrate\"\n", "")
		if err := os.WriteFile(filepath.Join(dir, "upkeep.toml"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		set := loaded(t, dir)
		set.Repositories = []string{"child"}
		if strings.Contains(text, "[workflows]") {
			set.Applies = &Applies{Workflow: "upkeep", By: []string{"owner"}, Repository: "child"}
		}
		if _, err := Check(set); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
	for _, text := range []string{upkeep + hourly, upkeep + at, upkeep + eachMachine} {
		if _, err := Check(scheduling(t, text)); err != nil {
			t.Error(err)
		}
	}
}

func TestTheTaskOfEachMachineIsRefusedWhereALabelKeepsAMachineFromIt(t *testing.T) {
	t.Parallel()
	const both = "\nlabels = [\"heavy\", \"signer\"]"
	labelled := func(more string) string {
		text := strings.Replace(upkeep, "command = \"clean\"", "command = \"clean\""+more, 1)
		return strings.Replace(text, "command = \"report\"", "command = \"report\""+more, 1)
	}
	const at = "schedule tidy: workflow upkeep, step "
	missing := func(where, remote string) string {
		return at + where + ": it names no label of remote " + remote + ", and each machine from it has a task of its own"
	}
	waits := func(where string) string {
		return at + where + ": it has labels and no label_wait, and each machine without a label has a task of its own"
	}
	gate := func(more string) string {
		return strings.Replace(labelled(both+"\nlabel_wait = \"1s\""), "command = \"swept\"", "command = \"swept\""+more, 1)
	}
	for name, c := range map[string]struct {
		text string
		want []string
	}{
		"for the factory":        {upkeep + hourly, nil},
		"every label and a time": {labelled(both+"\nlabel_wait = \"1s\"") + eachMachine, nil},
		"no label":               {upkeep + eachMachine, []string{missing("clean", "box"), missing("clean", "safe"), missing("report", "box"), missing("report", "safe")}},
		"one label":              {labelled("\nlabels = [\"heavy\"]\nlabel_wait = \"1s\"") + eachMachine, []string{missing("clean", "safe"), missing("report", "safe")}},
		"no time":                {labelled(both) + eachMachine, []string{waits("clean"), waits("report")}},
		"a gate with its own":    {gate("\nlabels = [\"heavy\"]") + eachMachine, []string{missing("clean, gate swept", "safe"), waits("clean, gate swept")}},
	} {
		set := scheduling(t, c.text)
		set.Remotes = map[string]Remote{"box": {Labels: []string{"heavy"}}, "safe": {Labels: []string{"signer"}}, "plain": {}}
		set.Machines = map[string][]string{"nuc": {"desk"}}
		got := ""
		if _, err := Check(set); err != nil {
			got = err.Error()
		}
		if want := strings.Join(c.want, "\n"); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

func TestAScheduleForMachinesMakesOneTaskForEachThatServes(t *testing.T) {
	t.Parallel()
	w := newUpkept(t, upkeep+eachMachine)
	on := func() string {
		var all []string
		for _, it := range w.made() {
			all = append(all, it.Run.Machine+" "+it.Run.Cause)
		}
		return strings.Join(all, ", ")
	}
	w.serve("host 1", "host 2")
	w.later(time.Hour)
	if got := on(); got != "host 1 pass, host 2 pass" {
		t.Fatal(got)
	}
	w.later(30 * time.Minute)
	w.serve("host 1", "host 2", "host 3")
	w.settle()
	if got := on(); got != "host 1 pass, host 2 pass, host 3 pass" {
		t.Fatalf("a machine that comes later: %s", got)
	}

	w.loop.Take = func(a Action) (string, []string) {
		if w.item(a.Item).Run.Machine == "host 2" {
			return "", nil
		}
		return w.loop.Worker, nil
	}
	w.later(30 * time.Minute)
	w.keeps([]string{"host 1", "host 3"}, []string{"host 1", "host 2", "host 3"})
	w.later(time.Minute)
	if got := on(); !strings.HasSuffix(got, "host 1 pass, host 2 ") {
		t.Fatalf("a machine that is away for a moment: %s", got)
	}
	w.serve("host 1", "host 3")
	w.settle()
	if got := on(); !strings.HasSuffix(got, "host 1 pass, host 2 away") {
		t.Fatalf("a machine that stays away: %s", got)
	}
	if stopped := w.stopped(); len(stopped) != 0 {
		t.Errorf("a machine that is away leaves %+v", stopped)
	}
	w.later(5 * time.Hour)
	before := len(w.made())
	w.loop.Take = nil
	w.serve("host 1", "host 2", "host 3")
	w.settle()
	if got := on(); len(w.made()) != before+1 || !strings.HasSuffix(got, "host 2 pass") {
		t.Errorf("a machine that serves again: %s", got)
	}
}

func TestARunKeepsItsStepsResultAndOutput(t *testing.T) {
	t.Parallel()
	w := newUpkept(t, upkeep+hourly)
	w.script("clean", "echo removed one\necho removed two\necho done > \"$SATELLE_ANSWER\"")
	w.later(time.Hour)
	w.count(1, "after an hour")
	id := w.made()[0].ID
	w.went(id, "clean pass report pass over")
	var said []string
	events, _ := w.store.Read(0)
	for _, e := range events {
		if e.Subject == id && e.Operation == OpFinished {
			w.must(with(e, func(r Result) { said = append(said, strings.TrimSpace(e.Station+" "+r.Gate)+": "+r.Reason) }))
		}
	}
	if got := strings.Join(said, "|"); got != "clean: removed one\nremoved two|clean swept: swept|report: report" {
		t.Errorf("%q", got)
	}
}

func TestARunTakesItsTitleAndTextFromItsScript(t *testing.T) {
	t.Parallel()
	w := newUpkept(t, upkeep+hourly)
	w.script("clean", "printf 'Two folders removed\\n\\nThey were left by a test.\\n' > \"$SATELLE_WORDING\"")
	w.later(time.Hour)
	w.count(1, "after an hour")
	it := w.made()[0]
	w.went(it.ID, "clean pass report pass over")
	if it.Title != "Two folders removed" || it.Text != "They were left by a test." || it.Run.Schedule != "tidy" {
		t.Errorf("it is named %q with the text %q, of the schedule %q", it.Title, it.Text, it.Run.Schedule)
	}
}

func TestARunTakesAlongAStoryThatWaitsAndLetsItGoAtItsEnd(t *testing.T) {
	t.Parallel()
	approved := strings.TrimSuffix(straight, " pass done")
	broken := strings.Replace(upkeep, "command = \"report\"", "command = \"report\"\nfail = \"broken\"", 1)
	for name, c := range map[string]struct{ flow, clean, report, want string }{
		"an end that passes":     {strings.Replace(upkeep, "[steps.over]\nend = true", "[steps.over]\nend = true\ncarried = \"pass\"", 1), "", "", straight},
		"an end that fails":      {broken, "", "exit 1", approved + " fail code pass unit-tests pass pr pass approval pass approved"},
		"an end without carried": {upkeep, "", "", approved},
		"a step that fails":      {upkeep, "", "exit 1", approved},
		"nothing to do":          {upkeep, "echo nothing > \"$SATELLE_ANSWER\"", "", approved},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := keptUp(t, scheduling(t, c.flow+hourly, "factory.toml", `start = "auto"`, `start = "person"`))
			own, stories := w.loop.Runners[KindCommand], w.another("host-1").Runners[KindCommand]
			w.loop.Runners[KindCommand] = fake(func(ctx context.Context, a Action) Report {
				if a.Workflow == "upkeep" {
					return own.Run(ctx, a)
				}
				return stories.Run(ctx, a)
			})
			w.inQueue("sto_1")
			w.script("clean", "echo 'sto_1 it is swept too' > \"$SATELLE_TAKE_ALONG\"\necho 'One story swept' > \"$SATELLE_WORDING\"\n"+c.clean)
			w.script("report", "echo \"$SATELLE_CARRIES\" > \"$WORLD/state/carries\"\n"+c.report)
			w.later(time.Hour)
			w.count(1, "after an hour")
			run := w.made()[0]
			var took []Along
			events, _ := w.store.Read(0)
			for _, e := range events {
				if e.Subject == run.ID && e.Operation == OpFinished {
					w.must(with(e, func(r Result) { took = append(took, r.Along...) }))
				}
			}
			if !slices.Equal(took, []Along{{Item: "sto_1", Reason: "it is swept too"}}) || run.Title != "One story swept" {
				t.Errorf("the run %q took along %+v", run.Title, took)
			}
			if got := w.state("carries"); c.clean == "" && got != "sto_1\n" {
				t.Errorf("the next step carries %q", got)
			}
			if !run.Ended || len(run.Carries) != 0 {
				t.Errorf("the run ended: %t, and carries %+v", run.Ended, run.Carries)
			}
			w.went("sto_1", c.want)
			if it := w.item("sto_1"); it.Task != "" {
				t.Errorf("it is still carried by %s", it.Task)
			}
			if c.want != straight {
				w.queued(KindOffer)
			}
		})
	}
}

func TestARunThatFoundNothingEndsAtItsFirstStep(t *testing.T) {
	t.Parallel()
	w := newUpkept(t, upkeep+hourly)
	w.script("clean", "echo looked here\necho all is clean\necho nothing > \"$SATELLE_ANSWER\"")
	w.later(time.Hour)
	w.count(1, "after an hour")
	it := w.made()[0]
	if !it.Ended || it.Step != "clean" || !it.Run.Nothing() || it.Run.Reason != "all is clean" || w.ran("swept")+w.ran("report") != 0 {
		t.Errorf("%+v\n%s", it.Run, w.history(it.ID))
	}

	w.script("clean", "echo perhaps > \"$SATELLE_ANSWER\"")
	w.later(time.Hour)
	it = w.made()[1]
	if !it.Ended || !it.Run.Failed() || !strings.Contains(it.Run.Reason, `the answer "perhaps", and that does not count: the answers are done and nothing`) {
		t.Errorf("another word: %+v", it.Run)
	}

	w.script("clean", "echo nothing > \"$SATELLE_ANSWER\"\nexit 1")
	w.later(time.Hour)
	if it = w.made()[2]; !it.Run.Failed() {
		t.Errorf("the word of a script that failed: %+v", it.Run)
	}
	applied, state := w.fold()
	if runs := w.made(); Faulted(applied, state, runs[0].ID) || !Faulted(applied, state, runs[2].ID) {
		t.Error("a run that failed is no fault, or one that found nothing is")
	}
}

func TestARunThatIsDueWhileTheLastOneGoesIsLeftOut(t *testing.T) {
	t.Parallel()
	w := newUpkept(t, upkeep+hourly)
	w.loop.Take = func(Action) (string, []string) { return "", nil }
	w.later(time.Hour)
	w.later(150 * time.Minute)
	w.count(1, "while the first run goes")
	w.loop.Take = nil
	w.settle()
	w.count(1, "when the first run has ended, before the next time")
	w.later(29 * time.Minute)
	w.count(1, "before the next time")
	w.later(time.Minute)
	w.count(2, "at the next time")

	parked := newUpkept(t, strings.Replace(upkeep, "gates = [\"swept\"]\n", "gates = [\"swept\"]\nfail = \"aside\"\n", 1)+"[steps.aside]\npark = true\n\n"+hourly)
	parked.script("clean", "exit 1")
	parked.later(time.Hour)
	parked.later(5 * time.Hour)
	parked.count(1, "while the first run is set aside")
}

func TestMissedRunsBecomeOne(t *testing.T) {
	t.Parallel()
	for name, schedule := range map[string]string{"every": hourly, "at": nightly} {
		w := newUpkept(t, upkeep+schedule)
		w.later(24 * time.Hour)
		w.count(1, name+": after a day")
		w.later(7 * 24 * time.Hour)
		w.count(2, name+": after a week that nothing ran")
		w.settle()
		w.count(2, name+": a moment later")
	}
}

func TestAScheduledTaskIsNotCountedAsAStory(t *testing.T) {
	t.Parallel()
	w := newUpkept(t, upkeep+hourly+"\n[waiting]\nmin = 1\nmax = 1\nlast = \"1d\"\nwindow = \"1d\"\n")
	w.loop.Take = func(Action) (string, []string) { return "", nil }
	w.later(time.Hour)
	w.count(1, "after an hour")
	id := w.made()[0].ID
	applied, state := w.fold()
	d := deciding(applied, state, w.now())
	if in, next, flow := applied.Intake(state, w.now()), WhatNext(applied, state, w.now()), applied.Flow(state, w.now()); in.Waiting != 0 || next.Ready != 0 || flow.Waiting != 0 || len(d.backlog(Duration(day)).Ready) != 0 {
		t.Errorf("it waits like a story: %+v %+v %+v", in, next, flow)
	}
	for _, v := range Views(applied, state, nil, w.now(), nil) {
		if slices.ContainsFunc(v.Entries, func(e Entry) bool { return e.ID == id }) != (v.Kind == InWaiting) || v.Name == "clean" {
			t.Errorf("it is listed in %s %s", v.Kind, v.Name)
		}
	}
	w.must(w.book.Create("sto_1", Created{}, owner))
	w.refused(w.book.Pause(id, "", time.Time{}, "not now", keeper), "is a task")
	w.loop.Take = func(a Action) (string, []string) {
		if a.Item != id {
			return "", nil
		}
		w.pass(time.Minute)
		return w.loop.Worker, nil
	}
	w.settle()
	applied, state = w.fold()
	if in := applied.Intake(state, w.now()); in.Finished != 0 || len(state.Finished) != 0 || state.endedAfter(time.Time{}) != 0 || !state.Items[id].Ended {
		t.Errorf("it finished like a story: %+v %v", in, state.Finished)
	}
}

func TestAFailedRunIsForTheOrchestratorUnlessTheWorkflowAsksAPerson(t *testing.T) {
	t.Parallel()
	w := newUpkept(t, upkeep+hourly)
	w.script("clean", "echo the disk is full\nexit 1")
	for range 3 {
		w.later(time.Hour)
	}
	w.count(3, "after three hours")
	got := w.stopped()
	if len(got) != 1 || got[0].ID != w.made()[2].ID || got[0].Title != "tidy" || !strings.Contains(got[0].What, "the disk is full") {
		t.Fatalf("%+v", got)
	}
	w.script("clean", "echo nothing > \"$SATELLE_ANSWER\"")
	w.later(time.Hour)
	if got := w.stopped(); len(got) != 0 {
		t.Errorf("after a run that found nothing: %+v", got)
	}

	ends := newUpkept(t, strings.Replace(upkeep, "command = \"report\"", "command = \"report\"\nfail = \"broken\"", 1)+hourly)
	ends.script("report", "exit 1")
	ends.later(time.Hour)
	if got := ends.stopped(); len(got) != 1 || got[0].Step != "broken" {
		t.Errorf("an end that carries a failure: %+v", got)
	}

	for word, want := range map[string]string{"": ForOrchestrator, ForPerson: ForPerson} {
		text := strings.Replace(upkeep, "gates = [\"swept\"]\n", "gates = [\"swept\"]\nfail = \"aside\"\n", 1) + "[steps.aside]\npark = true\n"
		if word != "" {
			text += "for = \"" + word + "\"\n"
		}
		aside := newUpkept(t, text+hourly)
		aside.script("clean", "exit 1")
		aside.later(time.Hour)
		if got, is := aside.aside(aside.made()[0].ID); !is || got.For != want {
			t.Errorf("a step set aside with for = %q waits for %+v", word, got)
		}
	}

	machine := newUpkept(t, upkeep+eachMachine)
	machine.script("clean", "exit 1")
	machine.later(time.Hour)
	if there, gone := machine.stopped(), machine.stopped("host 1"); len(there) != 1 || len(gone) != 0 {
		t.Errorf("a machine that failed gives %+v, and when it is gone %+v", there, gone)
	}
}

func TestARunThatIsLeftOutLeavesNoActionOpen(t *testing.T) {
	t.Parallel()
	for who, verdict := range map[string]Verdict{ForPerson: Passed, ForOrchestrator: Failed} {
		w := keptUp(t, judging(scheduling(t, upkeep+eachMachine), 1))
		w.script("clean", "printf 'kind = \"do\"\\ntitle = \"t\"\\nreason = \"r\"\\nsteps = [\"a\"]\\n' > \"$SATELLE_ACTION\"")
		w.judges("judge-do", verdict)
		w.later(time.Hour)
		run := w.made()[0]
		w.isFor(run.ID, who)
		w.serve()
		w.settle()
		if it := w.item(run.ID); it.Run.Cause != CauseAway || it.Call != nil {
			t.Errorf("the run that waited for %s ended as %q, and its action is %+v", who, it.Run.Cause, it.Call)
		}
		w.refused(w.book.Withdraw(run.Call.ID, "its machine is away", orchestrator), "no open action")
	}
}

func TestAScheduleOnHoldMakesNoRunUntilItIsReleased(t *testing.T) {
	t.Parallel()
	w := newUpkept(t, upkeep+hourly)
	w.loop.Take = func(Action) (string, []string) { return "", nil }
	w.later(time.Hour)
	w.must(w.book.HoldSchedule("tidy", "the disk is swapped", keeper))
	w.loop.Take = nil
	w.settle()
	if it := w.made()[0]; !it.Ended {
		t.Error("the run that went when it was put on hold did not end")
	}
	w.later(10*time.Hour + 30*time.Minute)
	w.count(1, "on hold")
	w.must(w.book.UnholdSchedule("tidy", keeper))
	w.settle()
	w.count(1, "released, before the next time")
	w.later(29 * time.Minute)
	w.count(1, "released, a minute before the next time")
	w.later(time.Minute)
	w.count(2, "released, at the next time")
}

func TestWhoMayStartOrHoldAScheduleAndWhatIsRefused(t *testing.T) {
	t.Parallel()
	w := newUpkept(t, upkeep+eachMachine)
	both := []string{"host 1", "host 2"}
	for _, by := range []Actor{bystander, satelle} {
		w.refused(w.starts("", both, by), "is neither")
		w.refused(w.book.HoldSchedule("tidy", "wait", by), "is neither")
		w.refused(w.book.UnholdSchedule("tidy", by), "is neither")
	}
	_, err := w.book.StartSchedule("none", "", both, w.newID, keeper)
	w.refused(err, `have no schedule "none"`)
	w.refused(w.book.HoldSchedule("tidy", "", keeper), "needs a reason")
	w.refused(w.book.UnholdSchedule("tidy", keeper), "is not on hold")
	w.refused(w.starts("host 9", both, keeper), "host 9 does not serve")
	w.refused(w.starts("", nil, keeper), "no machine serves")

	first := w.now().Add(time.Hour)
	if rows := w.rows(both...); len(rows) != 2 || rows[0].Machine != "host 1" || rows[1].Machine != "host 2" || rows[0].Last != nil || !rows[0].Next.Equal(first) || rows[0].When != "every 1h0m0s" {
		t.Errorf("before a run: %+v", rows)
	}
	w.must(w.book.HoldSchedule("tidy", "wait", orchestrator))
	w.refused(w.book.HoldSchedule("tidy", "wait", orchestrator), "already on hold")
	if rows := w.rows(both...); rows[0].Held == nil || rows[0].Held.By != orchestrator.Name || rows[0].Held.Reason != "wait" || !rows[0].Next.IsZero() {
		t.Errorf("on hold: %+v", rows)
	}
	w.must(w.starts("host 2", both, orchestrator))
	w.count(1, "started for one machine while on hold")
	w.refused(w.starts("host 2", both, keeper), "still goes: tsk_")
	w.must(w.starts("", both, keeper))
	w.count(2, "started where no run goes")
	w.refused(w.starts("", both, keeper), "still goes")
	if rows := w.rows(both...); rows[0].Running == nil || rows[1].Running == nil {
		t.Errorf("while they go: %+v", rows)
	}
	w.must(w.book.UnholdSchedule("tidy", keeper))
	began := w.now()
	w.serve(both...)
	w.later(time.Minute)
	if rows := w.rows(both...); rows[0].Running != nil || rows[0].Last.Result() != "passed" || rows[0].Last.Item != w.made()[1].ID || !rows[0].Next.Equal(began.Add(time.Hour)) {
		t.Errorf("after a run: %+v", rows)
	}

	single := newUpkept(t, upkeep+hourly+"\n[[route]]\nfrom = [\"over\"]\nto = \"clean\"\n")
	single.later(time.Hour)
	single.refused(single.book.Move(single.made()[0].ID, "clean", "", "again", owner), "goes no further")
	single.refused(single.starts("host 1", both, keeper), "is for the factory")
}

func TestTwoLoopsOnOneLedgerMakeOneRun(t *testing.T) {
	t.Parallel()
	w := newUpkept(t, upkeep+hourly)
	other := w.another("host-2")
	other.Machines = w.loop.Machines
	w.runs(other)
	w.store.races = 5
	loops := []*Loop{w.loop, other}
	for _, l := range loops {
		l.Take = func(Action) (string, []string) { return l.Worker, nil }
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	for hour := 1; hour <= 6; hour++ {
		w.pass(time.Hour)
		ended := make(chan error, len(loops))
		for _, l := range loops {
			go func() { ended <- l.Run(ctx) }()
		}
		for {
			made := w.made()
			if ctx.Err() != nil || len(made) >= hour && !slices.ContainsFunc(made, func(it *Item) bool { return !it.Ended }) {
				break
			}
			time.Sleep(time.Millisecond)
		}
		cancel()
		for range loops {
			if err := <-ended; !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		}
		ctx, cancel = context.WithTimeout(t.Context(), time.Minute)
		w.count(hour, fmt.Sprintf("after %d hours", hour))
	}
	cancel()
	starts := map[string]int{}
	events, _ := w.store.Read(0)
	for _, e := range events {
		if e.Operation == OpStarted {
			starts[e.Subject+" "+e.Station+" "+strings.SplitN(e.Evidence, `"Gate":`, 2)[len(strings.SplitN(e.Evidence, `"Gate":`, 2))-1]]++
		}
	}
	for _, name := range slices.Sorted(maps.Keys(starts)) {
		if starts[name] != 1 {
			t.Errorf("%s was started %d times", name, starts[name])
		}
	}
}
