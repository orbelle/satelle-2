package engine

import (
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func lackingSet() *Set {
	set := staffed("one")
	set.Workflows["job"] = Workflow{Name: "job", Start: "first", Steps: map[string]Step{
		"first": {Command: "it", Gates: [][]string{{"clean"}}, Pass: "last"}, "aside": {Park: true}, "last": {End: true}},
		Routes: []Route{{From: []string{"first"}, To: "aside"}, {From: []string{"aside"}, To: "first"}}}
	set.Gates["clean"] = Gate{Command: "it"}
	return set
}

func (w *world) lacking(id string) (all []string) {
	w.t.Helper()
	for _, l := range w.item(id).Lacks {
		all = append(all, l.Step+" "+l.Gate+" at "+l.Machine+": "+l.Why)
	}
	return all
}

func (w *world) givesBack(id, worker, machine string, lacks string) {
	w.t.Helper()
	due := w.due(KindCommand, id)
	if len(due) != 1 {
		w.t.Fatalf("%d are due\n%s", len(due), w.history(id))
	}
	w.must(w.book.begin(due[0], satelle, worker, Author{Machine: machine}))
	begun := w.book.Begun(func(a Action) bool { return a.Item == id })
	begun[0].Lacks = lacks
	w.must(w.book.lose(begun[0], "it is given back", satelle))
}

func TestWhatAMachineLacksStaysWithTheStoryAfterItIsSentBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t, lackingSet())
	w.create("sto_1", Created{Workflow: "job"})
	w.must(w.book.Revise("sto_1", Revision{ID: "a"}, satelle))
	w.givesBack("sto_1", "host 1", "nut (host 1)", "a pen")
	w.givesBack("sto_1", "host 2", "mac (host 2)", "ink")
	w.givesBack("sto_1", "host 2", "mac (host 2)", "")
	w.givesBack("sto_1", "host 1", "nut (host 1)", "a better pen")
	w.givesBack("sto_1", "serve", "", "paper")
	want := []string{"first  at mac (host 2): ink", "first  at nut (host 1): a better pen", "first  at host-1: paper"}
	if got := w.lacking("sto_1"); !slices.Equal(got, want) {
		t.Fatalf("the story holds %q, and not %q", got, want)
	}
	w.must(w.book.Move("sto_1", "aside", "", "wait", w.person("ann")))
	w.must(w.book.Move("sto_1", "first", "", "go on", w.person("ann")))
	if got := w.lacking("sto_1"); !slices.Equal(got, want) {
		t.Errorf("after it was sent back the story holds %q, and not %q", got, want)
	}
	due := w.due(KindCommand, "sto_1")
	w.must(w.book.begin(due[0], satelle, "host 3", Author{}))
	w.must(w.book.Finish(due[0].Answer(Passed, ""), satelle))
	w.givesBack("sto_1", "host 1", "nut (host 1)", "a scanner")
	if got := w.lacking("sto_1"); !slices.Equal(got, append(want, "first clean at nut (host 1): a scanner")) {
		t.Errorf("with a gate it holds %q", got)
	}
}

func TestWhoeverMayChangeSaysThatAMachineHasChangedAndTheLedgerSaysWhoAndWhen(t *testing.T) {
	t.Parallel()
	w := newWorld(t, lackingSet())
	at := func(worker string) func(Lacking) bool { return func(l Lacking) bool { return l.Worker == worker } }
	for id, by := range map[string]Actor{"sto_1": w.person("only-change"), "sto_2": orchestrator} {
		w.create(id, Created{Workflow: "job"})
		w.must(w.book.Revise(id, Revision{ID: "a"}, satelle))
		w.givesBack(id, "host 1", "nut (host 1)", "a pen")
		w.givesBack(id, "host 2", "mac (host 2)", "ink")
		before := len(w.store.events)
		w.refused(w.book.MachineChanged(id, "nut", "it is there", at("host 1"), w.person("cy")), "this needs the right change")
		w.refused(w.book.MachineChanged(id, "nut", " ", at("host 1"), by), "say what has changed at nut")
		w.refused(w.book.MachineChanged(id, "oak", "it is there", at("host 3"), by), "no step and no gate of "+id+" is kept from oak")
		if len(w.store.events) != before {
			t.Fatal("what was refused is in the ledger")
		}
		w.pass(1)
		w.must(w.book.MachineChanged(id, "nut", "it is there", at("host 1"), by))
		if got := w.lacking(id); !slices.Equal(got, []string{"first  at mac (host 2): ink"}) {
			t.Errorf("%s still holds %q", id, got)
		}
		e := w.store.events[len(w.store.events)-1]
		if e.Operation != OpMachineChanged || e.Subject != id || e.Actor != by.Name || e.At != w.now().Format(time.RFC3339Nano) {
			t.Errorf("the ledger says %+v", e)
		}
	}
}

func TestWhatAScriptSaysTheMachineLacksCountsOnlyWhenItExitsWith75(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	scripts := Commands{Scripts: func(string) string { return dir }, Work: func(string) string { return dir }, Hide: func(text string) string {
		if text == "a key 4711\n" {
			return "a key\n"
		}
		return text
	}}
	for name, c := range map[string]struct {
		kind   Kind
		gate   string
		script string
		want   string
		says   Verdict
	}{
		"a step":              {KindCommand, "", "echo 'a key 4711' > \"$SATELLE_LACKS\"; exit 75", "a key", Cannot},
		"a gate":              {KindCommand, "clean", "echo 'a pen' > \"$SATELLE_LACKS\"; exit 75", "a pen", Cannot},
		"it passes":           {KindCommand, "", "echo 'a pen' > \"$SATELLE_LACKS\"", "", Passed},
		"it fails":            {KindCommand, "clean", "echo 'a pen' > \"$SATELLE_LACKS\"; exit 1", "", Failed},
		"it says nothing":     {KindCommand, "", "exit 75", "", Cannot},
		"it says a blank":     {KindCommand, "", "echo ' ' > \"$SATELLE_LACKS\"; exit 75", "", Cannot},
		"no answer is there":  {KindCheck, "clean", "test -z \"${SATELLE_LACKS:-}\" && exit 75", "", Cannot},
		"it asks for a check": {KindAsk, "clean", "echo 'a line' > \"$SATELLE_LACKS\"; exit 75", "a line", Cannot},
	} {
		t.Run(name, func(t *testing.T) {
			script := filepath.Base(t.Name())
			if err := writeScript(filepath.Join(dir, script), []byte("#!/bin/sh\n"+c.script+"\n")); err != nil {
				t.Fatal(err)
			}
			if r := scripts.Run(t.Context(), Action{Kind: c.kind, Item: "sto_1", Step: "first", Gate: c.gate, Command: script}); r.Verdict != c.says || r.Lacks != c.want {
				t.Errorf("it says %+v", r)
			}
		})
	}
}
